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

package gwsvc

import (
	"context"
	"encoding/json"
	"errors"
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

// kindConfig is a gateway configuration of kind named handle, with spec and metadata extras.
func kindConfig(t *testing.T, kind, handle string, spec any, meta map[string]any) json.RawMessage {
	t.Helper()
	metadata := map[string]any{"name": handle}
	for k, v := range meta {
		metadata[k] = v
	}
	cfg, err := json.Marshal(map[string]any{
		"apiVersion": "gateway.api-platform.wso2.com/v1", "kind": kind, "metadata": metadata, "spec": spec,
	})
	require.NoError(t, err)
	return cfg
}

// importedAs is an import record of an object the gateway created earlier, with id as its target.
func importedAs(id uuid.UUID) *gwmodels.GatewayImport {
	return &gwmodels.GatewayImport{TargetKind: gwmodels.ImportTargetArtifact, TargetID: id, DeployedArtifactID: &id}
}

// itemErrorText is err's text when the gateway may see it, and "" when only "import failed" reaches the gateway.
func itemErrorText(err error) string {
	var ie *itemError
	if errors.As(err, &ie) {
		return ie.msg
	}
	return ""
}

// kindRepos are the mocked repositories behind the provider and proxy importers. Every lookup finds nothing and
// every write succeeds until a test says otherwise.
type kindRepos struct {
	providers *gwrepomocks.LLMProviderRepositoryMock
	proxies   *gwrepomocks.LLMProxyRepositoryMock
	templates *gwrepomocks.LLMProviderTemplateRepositoryMock
	artifacts *gwrepomocks.ArtifactRepositoryMock
	core      *gwtest.Core
	project   uuid.UUID
}

func newKindRepos() *kindRepos {
	r := &kindRepos{project: uuid.New()}
	r.providers = &gwrepomocks.LLMProviderRepositoryMock{
		CreateFunc: func(_ *gorm.DB, p *gwmodels.LLMProvider, _, _, _, _ string) error {
			p.UUID = uuid.New()
			return nil
		},
		GetByUUIDFunc: func(id, _ string) (*gwmodels.LLMProvider, error) {
			return &gwmodels.LLMProvider{UUID: uuid.MustParse(id), Description: "kept"}, nil
		},
		GetByHandleFunc: func(handle, _ string) (*gwmodels.LLMProvider, error) {
			return &gwmodels.LLMProvider{UUID: uuid.New(), Configuration: gwmodels.LLMProviderConfig{Handle: handle}}, nil
		},
		UpdateFunc: func(context.Context, *gwmodels.LLMProvider, string, string) error { return nil },
	}
	r.providers.WithTxFunc = func(*gorm.DB) gwrepo.LLMProviderRepository { return r.providers }
	r.proxies = &gwrepomocks.LLMProxyRepositoryMock{
		CreateFunc: func(_ context.Context, p *gwmodels.LLMProxy, _, _, _, _ string) error {
			p.UUID = uuid.New()
			return nil
		},
		GetByIDCtxFunc: func(context.Context, string, string) (*gwmodels.LLMProxy, error) {
			return &gwmodels.LLMProxy{Description: "kept"}, nil
		},
		UpdateFunc: func(*gwmodels.LLMProxy, string, string) error { return nil },
	}
	r.proxies.WithTxFunc = func(*gorm.DB) gwrepo.LLMProxyRepository { return r.proxies }
	r.templates = &gwrepomocks.LLMProviderTemplateRepositoryMock{
		GetByHandleFunc: func(handle, ouID string) (*gwmodels.LLMProviderTemplate, error) {
			return &gwmodels.LLMProviderTemplate{UUID: uuid.New(), Handle: handle, OUID: ouID}, nil
		},
	}
	r.templates.WithTxFunc = func(*gorm.DB) gwrepo.LLMProviderTemplateRepository { return r.templates }
	r.artifacts = &gwrepomocks.ArtifactRepositoryMock{
		NameVersionTakenFunc: func(string, string, string, *uuid.UUID) (bool, error) { return false, nil },
	}
	r.artifacts.WithTxFunc = func(*gorm.DB) gwrepo.ArtifactRepository { return r.artifacts }
	r.core = &gwtest.Core{GetProjectFunc: func(_ context.Context, _, name string) (*modkit.Project, error) {
		if name != "Test" {
			return nil, modkit.ErrNotFound
		}
		return &modkit.Project{ID: r.project.String(), Name: name}, nil
	}}
	return r
}

func (r *kindRepos) providerImporter() kindImporter {
	return newProviderImporter(r.providers, NewLLMProviderTemplateService(r.templates, NewLLMTemplateStore(), nil), r.artifacts)
}

func (r *kindRepos) proxyImporter() kindImporter {
	return newProxyImporter(r.proxies, r.providers, r.artifacts, r.core)
}

func importerInput(cfg json.RawMessage, rec *gwmodels.GatewayImport) importInput {
	var doc struct {
		Metadata struct{ Name string } `json:"metadata"`
	}
	_ = json.Unmarshal(cfg, &doc)
	return importInput{OUID: uuid.NewString(), Handle: doc.Metadata.Name, Config: cfg, Record: rec, EnvironmentID: uuid.New()}
}

func gwProviderSpec() map[string]any {
	return map[string]any{
		"displayName": "Acme on GW", "version": "v1.0", "context": "/acme", "vhost": "llm.example.com", "template": "acme",
		"upstream": map[string]any{"url": "https://llm.example.com"},
	}
}

func gwProxySpec() map[string]any {
	return map[string]any{
		"displayName": "Proxy x1", "version": "v1.0", "context": "/x1", "vhost": "x1.example.com",
		"provider": map[string]any{"id": "p1"},
	}
}

// A provider keeps the gateway's virtual host; a later push keeps what AMP owns, such as its description.
func TestProviderImporterKeepsTheVirtualHost(t *testing.T) {
	r := newKindRepos()
	cfg := kindConfig(t, kindLLMProvider, "acme-gw", gwProviderSpec(), nil)

	out, err := r.providerImporter().apply(context.Background(), nil, importerInput(cfg, nil))

	require.NoError(t, err)
	created := r.providers.CreateCalls()[0].P
	require.NotNil(t, created.Configuration.VHost)
	assert.Equal(t, "llm.example.com", *created.Configuration.VHost)
	assert.Equal(t, &created.UUID, out.ArtifactID)

	_, err = r.providerImporter().apply(context.Background(), nil, importerInput(cfg, importedAs(created.UUID)))

	require.NoError(t, err)
	updated := r.providers.UpdateCalls()[0].P
	assert.Equal(t, created.UUID, updated.UUID)
	assert.Equal(t, "kept", updated.Description)
}

// A pushed provider the importer can't read is refused with a reason the gateway may see; a store that fails is
// an error only logged.
func TestProviderImporterFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		spec     any
		imported bool
		fail     func(r *kindRepos)
		want     string // the item error; "" for an error only logged
	}{
		"spec not an object":   {spec: "text", want: "configuration is not a valid LlmProvider"},
		"no version":           {spec: map[string]any{"displayName": "Acme"}, want: "LlmProvider needs a displayName and a version"},
		"template lookup":      {fail: func(r *kindRepos) { r.templates.GetByHandleFunc = failingTemplate }},
		"name version lookup":  {fail: func(r *kindRepos) { r.artifacts.NameVersionTakenFunc = failingNameVersion }},
		"create":               {fail: func(r *kindRepos) { r.providers.CreateFunc = failingProviderCreate }},
		"stored provider read": {imported: true, fail: func(r *kindRepos) { r.providers.GetByUUIDFunc = failingProviderRead }},
		"update": {imported: true, fail: func(r *kindRepos) {
			r.providers.UpdateFunc = func(context.Context, *gwmodels.LLMProvider, string, string) error { return errStoreDown }
		}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newKindRepos()
			if tc.fail != nil {
				tc.fail(r)
			}
			spec := tc.spec
			if spec == nil {
				spec = gwProviderSpec()
			}
			var rec *gwmodels.GatewayImport
			if tc.imported {
				rec = importedAs(uuid.New())
			}

			_, err := r.providerImporter().apply(context.Background(), nil,
				importerInput(kindConfig(t, kindLLMProvider, "acme-gw", spec, nil), rec))

			require.Error(t, err)
			assert.Equal(t, tc.want, itemErrorText(err))
		})
	}
}

func failingTemplate(string, string) (*gwmodels.LLMProviderTemplate, error) { return nil, errStoreDown }

func failingNameVersion(string, string, string, *uuid.UUID) (bool, error) { return false, errStoreDown }

func failingProviderCreate(*gorm.DB, *gwmodels.LLMProvider, string, string, string, string) error {
	return errStoreDown
}

func failingProviderRead(string, string) (*gwmodels.LLMProvider, error) { return nil, errStoreDown }

// A proxy keeps the gateway's virtual host and the project its annotation names; a later push keeps what AMP owns.
func TestProxyImporterKeepsTheVirtualHost(t *testing.T) {
	r := newKindRepos()
	cfg := kindConfig(t, kindLLMProxy, "x1", gwProxySpec(),
		map[string]any{"annotations": map[string]any{proxyProjectAnnotation: "Test"}})

	_, err := r.proxyImporter().apply(context.Background(), nil, importerInput(cfg, nil))

	require.NoError(t, err)
	created := r.proxies.CreateCalls()[0].P
	require.NotNil(t, created.Configuration.Vhost)
	assert.Equal(t, "x1.example.com", *created.Configuration.Vhost)
	assert.Equal(t, r.project, created.ProjectUUID)

	_, err = r.proxyImporter().apply(context.Background(), nil, importerInput(cfg, importedAs(created.UUID)))

	require.NoError(t, err)
	updated := r.proxies.UpdateCalls()[0].P
	assert.Equal(t, created.UUID, updated.UUID)
	assert.Equal(t, "kept", updated.Description)
}

// A pushed proxy the importer can't read or place is refused with a reason the gateway may see; a store that fails
// is an error only logged.
func TestProxyImporterFailures(t *testing.T) {
	inTest := map[string]any{"labels": map[string]any{proxyProjectLabel: "Test"}}
	for name, tc := range map[string]struct {
		spec     any
		meta     map[string]any
		imported bool
		fail     func(r *kindRepos)
		want     string // the item error; "" for an error only logged
	}{
		"spec not an object": {spec: "text", meta: inTest, want: "configuration is not a valid LlmProxy"},
		"no provider": {
			spec: map[string]any{"displayName": "Proxy x1", "version": "v1.0"}, meta: inTest,
			want: "LlmProxy needs a displayName, a version and a provider",
		},
		"no project":      {want: "LlmProxy needs a project"},
		"unknown project": {meta: map[string]any{"labels": map[string]any{proxyProjectLabel: "Other"}}, want: `project "Other" does not exist in Agent Manager`},
		"project lookup": {meta: inTest, fail: func(r *kindRepos) {
			r.core.GetProjectFunc = func(context.Context, string, string) (*modkit.Project, error) { return nil, errStoreDown }
		}},
		"project id not a UUID": {meta: inTest, fail: func(r *kindRepos) {
			r.core.GetProjectFunc = func(context.Context, string, string) (*modkit.Project, error) {
				return &modkit.Project{ID: "proj-1"}, nil
			}
		}},
		"provider lookup": {meta: inTest, fail: func(r *kindRepos) {
			r.providers.GetByHandleFunc = failingProviderRead
		}},
		"name version lookup": {meta: inTest, fail: func(r *kindRepos) { r.artifacts.NameVersionTakenFunc = failingNameVersion }},
		"create": {meta: inTest, fail: func(r *kindRepos) {
			r.proxies.CreateFunc = func(context.Context, *gwmodels.LLMProxy, string, string, string, string) error { return errStoreDown }
		}},
		"stored proxy read": {meta: inTest, imported: true, fail: func(r *kindRepos) {
			r.proxies.GetByIDCtxFunc = func(context.Context, string, string) (*gwmodels.LLMProxy, error) { return nil, errStoreDown }
		}},
		"update": {meta: inTest, imported: true, fail: func(r *kindRepos) {
			r.proxies.UpdateFunc = func(*gwmodels.LLMProxy, string, string) error { return errStoreDown }
		}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newKindRepos()
			if tc.fail != nil {
				tc.fail(r)
			}
			spec := tc.spec
			if spec == nil {
				spec = gwProxySpec()
			}
			var rec *gwmodels.GatewayImport
			if tc.imported {
				rec = importedAs(uuid.New())
			}

			_, err := r.proxyImporter().apply(context.Background(), nil,
				importerInput(kindConfig(t, kindLLMProxy, "x1", spec, tc.meta), rec))

			require.Error(t, err)
			assert.Equal(t, tc.want, itemErrorText(err))
		})
	}
}

// A template whose store write fails is an error only logged, and a removal keeps the record when the template
// can't be deleted.
func TestTemplateImporterFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		imported, removal bool
		fail              func(templates *gwrepomocks.LLMProviderTemplateRepositoryMock)
		want              string // the item error; "" for an error only logged
	}{
		"spec not an object": {want: "configuration is not a valid LlmProviderTemplate"},
		"create": {fail: func(m *gwrepomocks.LLMProviderTemplateRepositoryMock) {
			m.CreateFunc = func(*gwmodels.LLMProviderTemplate) error { return errStoreDown }
		}},
		"update": {imported: true, fail: func(m *gwrepomocks.LLMProviderTemplateRepositoryMock) {
			m.UpdateFunc = func(*gwmodels.LLMProviderTemplate) error { return errStoreDown }
		}},
		"delete": {imported: true, removal: true, fail: func(m *gwrepomocks.LLMProviderTemplateRepositoryMock) {
			m.DeleteFunc = func(string, string) error { return errStoreDown }
		}},
	} {
		t.Run(name, func(t *testing.T) {
			templates := &gwrepomocks.LLMProviderTemplateRepositoryMock{}
			templates.WithTxFunc = func(*gorm.DB) gwrepo.LLMProviderTemplateRepository { return templates }
			imports := &gwrepomocks.GatewayImportRepositoryMock{} // Delete unset: the record must stay
			imports.WithTxFunc = func(*gorm.DB) gwrepo.GatewayImportRepository { return imports }
			var spec any = map[string]any{"displayName": "Acme LLM"}
			if tc.fail == nil {
				spec = "text"
			} else {
				tc.fail(templates)
			}
			var rec *gwmodels.GatewayImport
			if tc.imported {
				rec = &gwmodels.GatewayImport{TargetKind: gwmodels.ImportTargetTemplate, TargetID: uuid.New()}
			}
			importer := newTemplateImporter(NewLLMProviderTemplateService(templates, NewLLMTemplateStore(), nil), imports)
			in := importerInput(kindConfig(t, kindLLMProviderTemplate, "acme-llm", spec, nil), rec)

			var err error
			if tc.removal {
				err = importer.remove(context.Background(), nil, in)
			} else {
				_, err = importer.apply(context.Background(), nil, in)
			}

			require.Error(t, err)
			assert.Equal(t, tc.want, itemErrorText(err))
		})
	}
}

// An MCP proxy is refused before anything is written when its spec can't be read, it lacks a name or version, or
// the organization has no environment to bind it to.
func TestMCPImporterRefusals(t *testing.T) {
	artifacts := &gwrepomocks.ArtifactRepositoryMock{NameVersionTakenFunc: failingNameVersion}
	artifacts.WithTxFunc = func(*gorm.DB) gwrepo.ArtifactRepository { return artifacts }
	mcpSpecOK := map[string]any{"displayName": "GitHub Tools", "version": "v1.0", "upstream": map[string]any{"url": "https://mcp.example.com"}}
	for name, tc := range map[string]struct {
		spec  any
		noEnv bool
		want  string // the item error; "" for an error only logged
	}{
		"spec not an object":  {spec: "text", want: "configuration is not a valid Mcp"},
		"no version":          {spec: map[string]any{"displayName": "GitHub Tools"}, want: "Mcp needs a displayName and a version"},
		"no environment":      {spec: mcpSpecOK, noEnv: true, want: "the organization has no environment in Agent Manager"},
		"name version lookup": {spec: mcpSpecOK},
	} {
		t.Run(name, func(t *testing.T) {
			importer := newMCPImporter(&MCPProxyService{artifactRepo: artifacts})
			in := importerInput(kindConfig(t, kindMCPProxy, "github-tools", tc.spec, nil), nil)
			if tc.noEnv {
				in.EnvironmentID = uuid.Nil
			}

			_, err := importer.apply(context.Background(), nil, in)

			require.Error(t, err)
			assert.Equal(t, tc.want, itemErrorText(err))
			if tc.want == "" {
				assert.ErrorIs(t, err, errStoreDown)
			}
		})
	}
}

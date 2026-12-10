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
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
)

// itemErrorText is err's text when the gateway may see it, and "" when only "import failed" reaches it.
func itemErrorText(err error) string {
	var ie *itemError
	if errors.As(err, &ie) {
		return ie.msg
	}
	return ""
}

// importerRepos are the mocked repositories behind the template and provider importers. Every lookup finds an org
// template and no clash, and every write succeeds, until a test says otherwise.
type importerRepos struct {
	providers *gwrepomocks.LLMProviderRepositoryMock
	templates *gwrepomocks.LLMProviderTemplateRepositoryMock
	artifacts *gwrepomocks.ArtifactRepositoryMock
	stored    *gwmodels.LLMProvider // what GetByUUID reads
}

func newImporterRepos() *importerRepos {
	ref := "llm-providers/stored/upstream-auth"
	r := &importerRepos{stored: &gwmodels.LLMProvider{
		UUID: uuid.New(), Description: "kept", OpenAPISpec: "openapi: 3.0.0", ModelList: `[{"id":"m"}]`,
		Configuration: gwmodels.LLMProviderConfig{Upstream: &gwmodels.UpstreamConfig{Main: &gwmodels.UpstreamEndpoint{
			URL: "https://stored.example.com", Auth: &gwmodels.UpstreamAuth{SecretRef: &ref},
		}}},
	}}
	r.providers = &gwrepomocks.LLMProviderRepositoryMock{
		CreateFunc: func(_ *gorm.DB, p *gwmodels.LLMProvider, _, _, _, _ string) error {
			p.UUID = uuid.New()
			return nil
		},
		GetByUUIDFunc:     func(string, string) (*gwmodels.LLMProvider, error) { return r.stored, nil },
		UpdateRuntimeFunc: func(context.Context, *gwmodels.LLMProvider, string, string) error { return nil },
	}
	r.providers.WithTxFunc = func(*gorm.DB) gwrepo.LLMProviderRepository { return r.providers }
	r.templates = &gwrepomocks.LLMProviderTemplateRepositoryMock{
		GetByHandleFunc: func(handle, ouID string) (*gwmodels.LLMProviderTemplate, error) {
			return &gwmodels.LLMProviderTemplate{UUID: uuid.New(), Handle: handle, OUID: ouID, Origin: gwmodels.OriginGatewayAPI}, nil
		},
		CreateFunc:        func(t *gwmodels.LLMProviderTemplate) error { t.UUID = uuid.New(); return nil },
		UpdateIfNewerFunc: func(*gwmodels.LLMProviderTemplate, time.Time) (bool, error) { return true, nil },
	}
	r.templates.WithTxFunc = func(*gorm.DB) gwrepo.LLMProviderTemplateRepository { return r.templates }
	r.artifacts = &gwrepomocks.ArtifactRepositoryMock{
		NameVersionTakenFunc: func(string, string, string, *uuid.UUID) (bool, error) { return false, nil },
		MarkImportedFunc:     func(*gorm.DB, string, ...uuid.UUID) error { return nil },
	}
	r.artifacts.WithTxFunc = func(*gorm.DB) gwrepo.ArtifactRepository { return r.artifacts }
	return r
}

func (r *importerRepos) templateService() *LLMProviderTemplateService {
	return NewLLMProviderTemplateService(r.templates, NewLLMTemplateStore())
}

func (r *importerRepos) providerImporter() *providerImporter {
	return &providerImporter{providers: r.providers, templates: r.templateService(), artifacts: r.artifacts}
}

func (r *importerRepos) templateImporter() *templateImporter {
	return &templateImporter{templates: r.templateService()}
}

// importerConfig is a gateway configuration of kind named handle with spec.
func importerConfig(t *testing.T, kind, handle string, spec any) json.RawMessage {
	t.Helper()
	cfg, err := json.Marshal(map[string]any{
		"apiVersion": "gateway.api-platform.wso2.com/v1", "kind": kind, "metadata": map[string]any{"name": handle},
		"spec": spec,
	})
	require.NoError(t, err)
	return cfg
}

func importerProviderSpec() map[string]any {
	return map[string]any{
		"displayName": "Acme on GW", "version": "v1.0", "template": "acme",
		"upstream": map[string]any{"url": "https://llm.example.com", "auth": map[string]any{"type": "api-key", "value": "sk-raw"}},
	}
}

// providerInput is the input for a push of acme-gw with spec, for the existing artifact when set.
func providerInput(t *testing.T, spec any, existing *gwmodels.Artifact, mode metadataWriteMode) importInput {
	t.Helper()
	deployedAt := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	return importInput{
		OUID: uuid.NewString(), Handle: "acme-gw", Config: importerConfig(t, kindLLMProvider, "acme-gw", spec),
		DeployedAt: &deployedAt, Existing: existing, Mode: mode,
	}
}

func importedArtifact(id uuid.UUID) *gwmodels.Artifact {
	return &gwmodels.Artifact{UUID: id, Handle: "acme-gw", Kind: gwmodels.KindLLMProvider, Origin: gwmodels.OriginGatewayAPI}
}

// A pushed provider the importer can't read or store is refused with a reason the gateway may see; a store that
// fails is an error only logged.
func TestProviderImporterFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		spec     any
		existing bool
		mode     metadataWriteMode
		fail     func(r *importerRepos)
		want     string // the item error; "" for an error only logged
	}{
		"configuration not an object": {spec: "text", want: "configuration is not a valid LlmProvider"},
		"no version":                  {spec: map[string]any{"displayName": "Acme"}, want: "LlmProvider needs a displayName and a version"},
		"template lookup": {fail: func(r *importerRepos) {
			r.templates.GetByHandleFunc = func(string, string) (*gwmodels.LLMProviderTemplate, error) { return nil, errStoreDown }
		}},
		"unknown template": {
			fail: func(r *importerRepos) {
				r.templates.GetByHandleFunc = func(string, string) (*gwmodels.LLMProviderTemplate, error) {
					return nil, gorm.ErrRecordNotFound
				}
			},
			want: `LLM provider template "acme" does not exist in Agent Manager`,
		},
		"name version lookup": {fail: func(r *importerRepos) {
			r.artifacts.NameVersionTakenFunc = func(string, string, string, *uuid.UUID) (bool, error) { return false, errStoreDown }
		}},
		"name version taken": {
			fail: func(r *importerRepos) {
				r.artifacts.NameVersionTakenFunc = func(string, string, string, *uuid.UUID) (bool, error) { return true, nil }
			},
			want: `an artifact named "Acme on GW" version "v1.0" already exists in Agent Manager`,
		},
		"create": {fail: func(r *importerRepos) {
			r.providers.CreateFunc = func(*gorm.DB, *gwmodels.LLMProvider, string, string, string, string) error { return errStoreDown }
		}},
		"mark imported": {fail: func(r *importerRepos) {
			r.artifacts.MarkImportedFunc = func(*gorm.DB, string, ...uuid.UUID) error { return errStoreDown }
		}},
		"stored provider read before an update": {existing: true, mode: writeFullMetadata, fail: func(r *importerRepos) {
			r.providers.GetByUUIDFunc = func(string, string) (*gwmodels.LLMProvider, error) { return nil, errStoreDown }
		}},
		"update": {existing: true, mode: writeFullMetadata, fail: func(r *importerRepos) {
			r.providers.UpdateRuntimeFunc = func(context.Context, *gwmodels.LLMProvider, string, string) error { return errStoreDown }
		}},
		"stored provider read with nothing to write": {existing: true, mode: skipWorkingCopy, fail: func(r *importerRepos) {
			r.providers.GetByUUIDFunc = func(string, string) (*gwmodels.LLMProvider, error) { return nil, errStoreDown }
		}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newImporterRepos()
			if tc.fail != nil {
				tc.fail(r)
			}
			spec := tc.spec
			if spec == nil {
				spec = importerProviderSpec()
			}
			var existing *gwmodels.Artifact
			if tc.existing {
				existing = importedArtifact(r.stored.UUID)
			}

			_, err := r.providerImporter().apply(context.Background(), nil, providerInput(t, spec, existing, tc.mode))

			require.Error(t, err)
			assert.Equal(t, tc.want, itemErrorText(err))
			if tc.want == "" {
				assert.NotContains(t, err.Error(), "sk-raw")
			}
		})
	}
}

// A new provider is created by the gateway and marked imported, and its deployment content holds the sealed
// reference the repository left in place of the pushed credential.
func TestProviderImporterCreates(t *testing.T) {
	r := newImporterRepos()
	r.providers.CreateFunc = func(_ *gorm.DB, p *gwmodels.LLMProvider, _, _, _, _ string) error {
		p.UUID = uuid.New()
		ref := "llm-providers/" + p.UUID.String() + "/upstream-auth"
		p.Configuration.Upstream.Main.Auth.SecretRef, p.Configuration.Upstream.Main.Auth.Value = &ref, nil
		return nil
	}
	in := providerInput(t, importerProviderSpec(), nil, writeFullMetadata)

	out, err := r.providerImporter().apply(context.Background(), nil, in)

	require.NoError(t, err)
	created := r.providers.CreateCalls()[0]
	assert.Equal(t, "acme-gw", created.Handle)
	assert.Equal(t, importedBy, created.P.CreatedBy)
	assert.Equal(t, "acme", created.P.TemplateHandle)
	assert.Equal(t, providerRef(in.OUID, created.P.UUID, "acme-gw"), out.Deployed)
	require.Len(t, r.artifacts.MarkImportedCalls(), 1)
	assert.Equal(t, []uuid.UUID{created.P.UUID}, r.artifacts.MarkImportedCalls()[0].Ids)
	assert.Nil(t, r.artifacts.NameVersionTakenCalls()[0].Except)
	assert.NotContains(t, string(out.Content), "sk-raw")
	assert.Contains(t, string(out.Content), "llm-providers/"+created.P.UUID.String()+"/upstream-auth")
}

// A newer push over an import writes only its runtime, so what AMP owns is never written from a stale read; the
// import's own name and version are not a clash.
func TestProviderImporterUpdatesAnImport(t *testing.T) {
	r := newImporterRepos()
	in := providerInput(t, importerProviderSpec(), importedArtifact(r.stored.UUID), writeFullMetadata)

	out, err := r.providerImporter().apply(context.Background(), nil, in)

	require.NoError(t, err)
	assert.Empty(t, r.providers.CreateCalls())
	assert.Empty(t, r.artifacts.MarkImportedCalls(), "only what the import creates is marked")
	assert.Empty(t, r.providers.UpdateCalls(), "the full update is never used on an import")
	require.Len(t, r.providers.UpdateRuntimeCalls(), 1)
	call := r.providers.UpdateRuntimeCalls()[0]
	updated := call.P
	assert.Equal(t, r.stored.UUID, updated.UUID)
	assert.Equal(t, r.stored.UUID.String(), call.ProviderID)
	assert.Equal(t, in.OUID, call.OrgUUID)
	assert.Equal(t, "https://llm.example.com", updated.Configuration.Upstream.Main.URL)
	assert.Empty(t, updated.Description, "AMP's fields are not copied from the read")
	assert.Empty(t, updated.OpenAPISpec)
	assert.Empty(t, updated.ModelList)
	assert.Equal(t, &r.stored.UUID, r.artifacts.NameVersionTakenCalls()[0].Except)
	assert.Equal(t, r.stored.UUID, out.Deployed.ArtifactUUID)
}

// A newer push syncs AMP's proxies over the provider, once it is committed, only when it changes the key the provider
// checks.
func TestProviderImporterSyncsDependentsWhenTheKeyChanges(t *testing.T) {
	r := newImporterRepos()
	importer := r.providerImporter()
	importer.dependents.providers = &LLMProviderService{}
	push := func(spec map[string]any) importOutput {
		t.Helper()
		out, err := importer.apply(context.Background(), nil,
			providerInput(t, spec, importedArtifact(r.stored.UUID), writeFullMetadata))
		require.NoError(t, err)
		return out
	}

	assert.Nil(t, push(importerProviderSpec()).AfterCommit, "the key the provider checks is unchanged")
	assert.NotNil(t, push(apiKeyAuthSpec(importerProviderSpec())).AfterCommit)
}

// With a push no newer than the working copy, nothing is written or checked. The deployment is the push, with the
// stored credential reference.
func TestProviderImporterWritesNothingForAnOlderPush(t *testing.T) {
	r := newImporterRepos()
	in := providerInput(t, importerProviderSpec(), importedArtifact(r.stored.UUID), skipWorkingCopy)

	out, err := r.providerImporter().apply(context.Background(), nil, in)

	require.NoError(t, err)
	assert.Empty(t, r.providers.CreateCalls())
	assert.Empty(t, r.providers.UpdateRuntimeCalls())
	assert.Empty(t, r.artifacts.MarkImportedCalls())
	assert.Empty(t, r.artifacts.NameVersionTakenCalls())
	assert.Empty(t, r.templates.GetByHandleCalls())
	assert.Equal(t, providerRef(in.OUID, r.stored.UUID, "acme-gw"), out.Deployed)
	assert.NotContains(t, string(out.Content), "sk-raw")
	assert.Contains(t, string(out.Content), "llm-providers/stored/upstream-auth")
	assert.Contains(t, string(out.Content), "https://llm.example.com", "the content is what the gateway runs")
}

func TestProviderImporterDeployed(t *testing.T) {
	imp := newImporterRepos().providerImporter()
	ouID, id := uuid.NewString(), uuid.New()

	_, ok, err := imp.deployed(context.Background(), nil, importInput{OUID: ouID})
	require.NoError(t, err)
	assert.False(t, ok)

	ref, ok, err := imp.deployed(context.Background(), nil, importInput{OUID: ouID, Existing: importedArtifact(id)})
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, providerRef(ouID, id, "acme-gw"), ref)
}

// A pushed template the importer can't read or store is refused with a reason the gateway may see; a store that
// fails is an error only logged.
func TestTemplateImporterFailures(t *testing.T) {
	later := time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		spec any
		fail func(r *importerRepos)
		want string // the item error; "" for an error only logged
	}{
		"configuration not an object": {spec: "text", want: "configuration is not a valid LlmProviderTemplate"},
		"template lookup": {fail: func(r *importerRepos) {
			r.templates.GetByHandleFunc = func(string, string) (*gwmodels.LLMProviderTemplate, error) { return nil, errStoreDown }
		}},
		"AMP's template": {
			fail: func(r *importerRepos) {
				r.templates.GetByHandleFunc = func(handle, ouID string) (*gwmodels.LLMProviderTemplate, error) {
					return &gwmodels.LLMProviderTemplate{Handle: handle, OUID: ouID, Origin: gwmodels.OriginControlPlane}, nil
				}
			},
			want: `a template named "acme" was created in Agent Manager; rename the gateway's template to import it`,
		},
		"create": {fail: func(r *importerRepos) {
			r.templates.GetByHandleFunc = func(string, string) (*gwmodels.LLMProviderTemplate, error) {
				return nil, gorm.ErrRecordNotFound
			}
			r.templates.CreateFunc = func(*gwmodels.LLMProviderTemplate) error { return errStoreDown }
		}},
		"update": {fail: func(r *importerRepos) {
			r.templates.UpdateIfNewerFunc = func(*gwmodels.LLMProviderTemplate, time.Time) (bool, error) {
				return false, errStoreDown
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newImporterRepos()
			if tc.fail != nil {
				tc.fail(r)
			}
			spec := tc.spec
			if spec == nil {
				spec = map[string]any{"displayName": "Acme"}
			}
			in := importInput{
				OUID: uuid.NewString(), Handle: "acme", DeployedAt: &later,
				Config: importerConfig(t, kindLLMProviderTemplate, "acme", spec),
			}

			_, err := r.templateImporter().apply(context.Background(), nil, in)

			require.Error(t, err)
			assert.Equal(t, tc.want, itemErrorText(err))
		})
	}
}

// A newer push over an import is written on the condition that it is still newer. When another push that is newer
// still committed first, the write is skipped and the push succeeds, as a push that is not newer does.
func TestTemplateImporterWritesOnlyWhileStillNewer(t *testing.T) {
	stored := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	pushed := stored.Add(time.Hour)
	tplID := uuid.New()
	for name, wrote := range map[string]bool{"written": true, "a newer push committed first": false} {
		t.Run(name, func(t *testing.T) {
			r := newImporterRepos()
			r.templates.GetByHandleFunc = func(handle, ouID string) (*gwmodels.LLMProviderTemplate, error) {
				return &gwmodels.LLMProviderTemplate{
					UUID: tplID, Handle: handle, OUID: ouID, Name: "Acme v1", Description: "kept",
					Origin: gwmodels.OriginGatewayAPI, UpdatedAt: stored,
				}, nil
			}
			r.templates.UpdateIfNewerFunc = func(*gwmodels.LLMProviderTemplate, time.Time) (bool, error) { return wrote, nil }
			in := importInput{
				OUID: uuid.NewString(), Handle: "acme", DeployedAt: &pushed,
				Config: importerConfig(t, kindLLMProviderTemplate, "acme", map[string]any{"displayName": "Acme v2"}),
			}

			out, err := r.templateImporter().apply(context.Background(), nil, in)

			require.NoError(t, err)
			assert.Equal(t, importOutput{ResultID: tplID.String()}, out)
			require.Len(t, r.templates.UpdateIfNewerCalls(), 1)
			call := r.templates.UpdateIfNewerCalls()[0]
			assert.True(t, pushed.Equal(call.At))
			assert.Equal(t, "Acme v2", call.T.Name)
			assert.Equal(t, "kept", call.T.Description)
		})
	}
}

func TestTemplateImporterIsNeverDeployed(t *testing.T) {
	imp := newImporterRepos().templateImporter()

	assert.Empty(t, imp.artifactKind())
	_, ok, err := imp.deployed(context.Background(), nil, importInput{OUID: uuid.NewString(), Handle: "acme"})
	require.NoError(t, err)
	assert.False(t, ok)
}

// The service is built with the kind importers before their dependencies are used, so nil ones are fine.
func TestNewArtifactImportServiceRegistersTemplatesAndProviders(t *testing.T) {
	svc := NewArtifactImportService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)

	require.Contains(t, svc.importers, kindLLMProviderTemplate)
	require.Contains(t, svc.importers, kindLLMProvider)
	assert.NotContains(t, svc.importers, kindLLMProxy)
	assert.NotContains(t, svc.importers, kindMCPProxy)
	assert.Empty(t, svc.importers[kindLLMProviderTemplate].artifactKind())
	assert.Equal(t, gwmodels.KindLLMProvider, svc.importers[kindLLMProvider].artifactKind())
}

func TestWithSealedAuth(t *testing.T) {
	ref := "llm-providers/p/upstream-auth"
	sealed := &gwmodels.UpstreamAuth{SecretRef: &ref}
	path := []string{"spec", "upstream", "auth"}
	for name, tc := range map[string]struct {
		cfg  string
		auth *gwmodels.UpstreamAuth
		want string
	}{
		"replaces the pushed credential": {
			cfg:  `{"kind":"LlmProvider","spec":{"upstream":{"url":"u","auth":{"type":"api-key","value":"sk-raw"}},"x":1}}`,
			auth: sealed,
			want: `{"kind":"LlmProvider","spec":{"upstream":{"url":"u","auth":{"type":null,"secretRef":"llm-providers/p/upstream-auth"}},"x":1}}`,
		},
		"adds the reference where the push has none": {
			cfg: `{"spec":null}`, auth: sealed,
			want: `{"spec":{"upstream":{"auth":{"type":null,"secretRef":"llm-providers/p/upstream-auth"}}}}`,
		},
		"drops a credential nothing is stored for": {
			cfg:  `{"spec":{"upstream":{"url":"u","auth":{"value":"sk-raw"}}}}`,
			want: `{"spec":{"upstream":{"url":"u"}}}`,
		},
		"leaves a push without upstream as it is": {cfg: `{"spec":{"x":1}}`, want: `{"spec":{"x":1}}`},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := withSealedAuth(json.RawMessage(tc.cfg), tc.auth, path...)

			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(got))
		})
	}

	_, err := withSealedAuth(json.RawMessage(`{"spec":[1]}`), sealed, path...)
	require.Error(t, err)

	// The typed decode matches keys in any case, so a key that differs only in case would keep the pushed value.
	for name, cfg := range map[string]string{
		"auth":     `{"spec":{"upstream":{"url":"u","Auth":{"type":"api-key","value":"sk-raw"}}}}`,
		"both":     `{"spec":{"upstream":{"auth":{"value":"sk-raw"},"AUTH":{"value":"sk-raw"}}}}`,
		"upstream": `{"spec":{"Upstream":{"url":"u","auth":{"value":"sk-raw"}}}}`,
		"spec":     `{"Spec":{"upstream":{"url":"u","auth":{"value":"sk-raw"}}}}`,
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

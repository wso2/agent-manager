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
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

const mcpRawKey = "ghp-raw"

// mcpImporterRepos are the mocked repositories behind the MCP importer, over a database that runs no SQL. The stored
// proxy is an import whose one endpoint is bound to env, and every write succeeds, until a test says otherwise.
type mcpImporterRepos struct {
	proxies   *gwrepomocks.MCPProxyRepositoryMock
	endpoints *gwrepomocks.MCPProxyEndpointRepositoryMock
	artifacts *gwrepomocks.ArtifactRepositoryMock
	secrets   *gwtest.Secrets
	tx        *gorm.DB
	ouID      string
	env       uuid.UUID
	binding   uuid.UUID          // the stored proxy's binding to env
	stored    *gwmodels.MCPProxy // what GetByHandleForUpdate reads before the importer writes
	failRead  int                // the call of GetByHandleForUpdate that fails, counting from 1; 0 for none
	reads     int
}

func newMCPImporterRepos(t *testing.T) *mcpImporterRepos {
	t.Helper()
	database, err := gorm.Open(postgres.New(postgres.Config{Conn: &noopTxPool{}}), &gorm.Config{DisableAutomaticPing: true})
	require.NoError(t, err)
	r := &mcpImporterRepos{
		secrets: gwtest.NewSecrets(), tx: database, ouID: uuid.NewString(), env: uuid.New(), binding: uuid.New(),
	}
	r.stored = r.proxyBoundTo(r.env, gwmodels.OriginGatewayAPI)
	r.proxies = &gwrepomocks.MCPProxyRepositoryMock{
		CreateFunc: func(_ context.Context, _ *gorm.DB, p *gwmodels.MCPProxy, handle, _, _, _ string, _, _ *string) error {
			p.UUID, p.Artifact = uuid.New(), &gwmodels.Artifact{Handle: handle, Origin: gwmodels.OriginControlPlane}
			return nil
		},
		UpdateFunc: func(context.Context, *gorm.DB, *gwmodels.MCPProxy, string) error { return nil },
		GetByHandleForUpdateFunc: func(context.Context, *gorm.DB, string, string) (*gwmodels.MCPProxy, error) {
			r.reads++
			if r.reads == r.failRead {
				return nil, errStoreDown
			}
			if len(r.endpoints.CreateEndpointCalls()) == 0 {
				return r.stored, nil
			}
			return r.written(), nil
		},
	}
	r.endpoints = &gwrepomocks.MCPProxyEndpointRepositoryMock{
		CreateEndpointFunc:         func(context.Context, *gorm.DB, *gwmodels.MCPProxyEndpoint) error { return nil },
		DeleteEndpointFunc:         func(context.Context, *gorm.DB, uuid.UUID) error { return nil },
		AddEndpointEnvironmentFunc: func(context.Context, *gorm.DB, *gwmodels.MCPProxyEndpointEnvironment) error { return nil },
	}
	r.artifacts = &gwrepomocks.ArtifactRepositoryMock{
		NameVersionTakenFunc: func(string, string, string, *uuid.UUID) (bool, error) { return false, nil },
		MarkImportedFunc:     func(*gorm.DB, string, ...uuid.UUID) error { return nil },
		GetByUUIDFunc: func(string, string) (*gwmodels.Artifact, error) {
			return nil, gwerr.ErrArtifactNotFound
		},
		CreateFunc: func(*gorm.DB, *gwmodels.Artifact) error { return nil },
	}
	r.artifacts.WithTxFunc = func(*gorm.DB) gwrepo.ArtifactRepository { return r.artifacts }
	return r
}

// proxyBoundTo is a stored proxy of the pushed handle, created with origin, whose one endpoint is bound to env.
func (r *mcpImporterRepos) proxyBoundTo(env uuid.UUID, origin string) *gwmodels.MCPProxy {
	id, endpointID := uuid.New(), uuid.New()
	ref := gwsecret.MCPEndpoint(id, mcpImportEndpointHandle)
	header := "Authorization"
	return &gwmodels.MCPProxy{
		UUID: id, Description: "kept", CreatedBy: importedBy,
		Artifact:      &gwmodels.Artifact{UUID: id, Handle: "github-tools", Kind: gwmodels.KindMCPProxy, Origin: origin},
		Configuration: gwmodels.MCPProxyConfig{Name: "GitHub Tools", Version: "v1.0"},
		Endpoints: []gwmodels.MCPProxyEndpoint{{
			UUID: endpointID, MCPProxyUUID: id, Handle: mcpImportEndpointHandle,
			Configuration: gwmodels.MCPEndpointConfig{Upstream: &gwmodels.UpstreamEndpoint{
				URL: "https://stored.example.com/mcp", Auth: &gwmodels.UpstreamAuth{Header: &header, SecretRef: &ref},
			}},
			Environments: []gwmodels.MCPProxyEndpointEnvironment{{
				EndpointUUID: endpointID, EnvironmentUUID: env, MCPProxyUUID: id, ArtifactUUID: r.binding,
			}},
		}},
	}
}

// written is the proxy as the importer's writes left it.
func (r *mcpImporterRepos) written() *gwmodels.MCPProxy {
	p := *r.stored
	if creates := r.proxies.CreateCalls(); len(creates) > 0 {
		p = *creates[0].P
	}
	p.Endpoints = nil
	for _, c := range r.endpoints.CreateEndpointCalls() {
		endpoint := *c.Endpoint
		for _, e := range r.endpoints.AddEndpointEnvironmentCalls() {
			if e.Ee.EndpointUUID == endpoint.UUID {
				endpoint.Environments = append(endpoint.Environments, *e.Ee)
			}
		}
		p.Endpoints = append(p.Endpoints, endpoint)
	}
	return &p
}

func (r *mcpImporterRepos) importer() *mcpImporter {
	return &mcpImporter{mcp: &MCPProxyService{
		repo: r.proxies, endpointRepo: r.endpoints, artifactRepo: r.artifacts, secrets: r.secrets,
	}}
}

func (r *mcpImporterRepos) input(t *testing.T, spec any, existing bool, mode metadataWriteMode) importInput {
	t.Helper()
	cfg, err := json.Marshal(map[string]any{
		"apiVersion": "gateway.api-platform.wso2.com/v1", "kind": kindMCPProxy,
		"metadata": map[string]any{"name": "github-tools"}, "spec": spec,
	})
	require.NoError(t, err)
	in := importInput{OUID: r.ouID, EnvironmentID: r.env, Handle: "github-tools", Config: cfg, Mode: mode}
	if existing {
		in.Existing = r.stored.Artifact
	}
	return in
}

// importerMCPSpec is a pushed MCP proxy spec whose upstream auth is auth.
func importerMCPSpec(auth map[string]any) map[string]any {
	upstream := map[string]any{"url": "https://pushed.example.com/mcp"}
	if auth != nil {
		upstream["auth"] = auth
	}
	return map[string]any{
		"displayName": "GitHub Tools", "version": "v1.0", "context": "/github", "upstream": upstream,
		"specVersions": []string{"2025-06-18"},
	}
}

func rawMCPAuth() map[string]any {
	return map[string]any{"type": "api-key", "header": "Authorization", "value": mcpRawKey}
}

// A pushed MCP proxy the importer can't read, bind or store is refused with a reason the gateway may see; a store
// that fails is an error only logged. Neither carries the credential.
func TestMCPImporterFailures(t *testing.T) {
	otherEnv := func(origin string) func(r *mcpImporterRepos) {
		return func(r *mcpImporterRepos) { r.stored = r.proxyBoundTo(uuid.New(), origin) }
	}
	for name, tc := range map[string]struct {
		spec     any
		existing bool
		mode     metadataWriteMode
		noEnv    bool
		fail     func(r *mcpImporterRepos)
		want     string // the item error; "" for an error only logged
		logged   string // what an error only logged says; errStoreDown's text when unset
	}{
		"no environment":              {noEnv: true, want: "the gateway serves no environment in Agent Manager"},
		"configuration not an object": {spec: "text", want: "configuration is not a valid Mcp"},
		"no version": {
			spec: map[string]any{"displayName": "GitHub Tools"}, want: "Mcp needs a displayName and a version",
		},
		"stored proxy read": {existing: true, mode: skipWorkingCopy, fail: func(r *mcpImporterRepos) { r.failRead = 1 }},
		"name version lookup": {fail: func(r *mcpImporterRepos) {
			r.artifacts.NameVersionTakenFunc = func(string, string, string, *uuid.UUID) (bool, error) { return false, errStoreDown }
		}},
		"name version taken": {
			fail: func(r *mcpImporterRepos) {
				r.artifacts.NameVersionTakenFunc = func(string, string, string, *uuid.UUID) (bool, error) { return true, nil }
			},
			want: `an artifact named "GitHub Tools" version "v1.0" already exists in Agent Manager`,
		},
		"import bound elsewhere, newer push": {
			existing: true, mode: writeFullMetadata, fail: otherEnv(gwmodels.OriginGatewayAPI),
			want: `MCP proxy "github-tools" is bound to another environment`,
		},
		"import bound elsewhere, older push": {
			existing: true, mode: skipWorkingCopy, fail: otherEnv(gwmodels.OriginGatewayAPI),
			want: `MCP proxy "github-tools" is bound to another environment`,
		},
		"credential without a header": {
			spec: importerMCPSpec(map[string]any{"type": "api-key", "value": mcpRawKey}), logged: "authentication header and value must be provided together",
		},
		"create": {fail: func(r *mcpImporterRepos) {
			r.proxies.CreateFunc = func(context.Context, *gorm.DB, *gwmodels.MCPProxy, string, string, string, string, *string, *string) error {
				return errStoreDown
			}
		}},
		"update": {existing: true, mode: writeFullMetadata, fail: func(r *mcpImporterRepos) {
			r.proxies.UpdateFunc = func(context.Context, *gorm.DB, *gwmodels.MCPProxy, string) error { return errStoreDown }
		}},
		"endpoint delete": {existing: true, mode: writeFullMetadata, fail: func(r *mcpImporterRepos) {
			r.endpoints.DeleteEndpointFunc = func(context.Context, *gorm.DB, uuid.UUID) error { return errStoreDown }
		}},
		"endpoint store": {fail: func(r *mcpImporterRepos) {
			r.endpoints.CreateEndpointFunc = func(context.Context, *gorm.DB, *gwmodels.MCPProxyEndpoint) error { return errStoreDown }
		}},
		"saved proxy read": {fail: func(r *mcpImporterRepos) { r.failRead = 1 }},
		"saved proxy unbound": {fail: func(r *mcpImporterRepos) {
			r.proxies.GetByHandleForUpdateFunc = func(context.Context, *gorm.DB, string, string) (*gwmodels.MCPProxy, error) {
				return &gwmodels.MCPProxy{UUID: uuid.New()}, nil
			}
		}, logged: `imported MCP proxy "github-tools" is not bound to environment`},
		"mark imported": {fail: func(r *mcpImporterRepos) {
			r.artifacts.MarkImportedFunc = func(*gorm.DB, string, ...uuid.UUID) error { return errStoreDown }
		}},
		"content read": {fail: func(r *mcpImporterRepos) { r.failRead = 2 }},
	} {
		t.Run(name, func(t *testing.T) {
			r := newMCPImporterRepos(t)
			if tc.fail != nil {
				tc.fail(r)
			}
			spec := tc.spec
			if spec == nil {
				spec = importerMCPSpec(rawMCPAuth())
			}
			in := r.input(t, spec, tc.existing, tc.mode)
			if tc.noEnv {
				in.EnvironmentID = uuid.Nil
			}

			_, err := r.importer().apply(context.Background(), r.tx, in)

			require.Error(t, err)
			assert.Equal(t, tc.want, itemErrorText(err))
			assert.NotContains(t, err.Error(), mcpRawKey)
			switch {
			case tc.want != "":
			case tc.logged != "":
				assert.Contains(t, err.Error(), tc.logged)
			default:
				assert.ErrorIs(t, err, errStoreDown)
			}
		})
	}
}

// A new proxy is an organization proxy whose one endpoint is bound to the gateway's environment; it and the binding
// are marked imported, and the deployment holds the sealed credential's reference, never the pushed value.
func TestMCPImporterCreatesAnOrgImport(t *testing.T) {
	r := newMCPImporterRepos(t)
	in := r.input(t, importerMCPSpec(rawMCPAuth()), false, writeFullMetadata)

	out, err := r.importer().apply(context.Background(), r.tx, in)

	require.NoError(t, err)
	require.Len(t, r.proxies.CreateCalls(), 1)
	created := r.proxies.CreateCalls()[0]
	assert.Equal(t, "github-tools", created.Handle)
	assert.Nil(t, created.ProjectUUID)
	assert.Nil(t, created.ProjectName)
	assert.Equal(t, importedBy, created.P.CreatedBy)
	assert.Equal(t, "GitHub Tools", created.P.Configuration.Name)
	require.Len(t, r.endpoints.CreateEndpointCalls(), 1)
	endpoint := r.endpoints.CreateEndpointCalls()[0].Endpoint
	assert.Equal(t, mcpImportEndpointHandle, endpoint.Handle)
	assert.False(t, isBoolTrue(endpoint.Configuration.Security.Enabled))
	require.Len(t, r.endpoints.AddEndpointEnvironmentCalls(), 1)
	bound := r.endpoints.AddEndpointEnvironmentCalls()[0].Ee
	assert.Equal(t, r.env, bound.EnvironmentUUID)
	assert.Equal(t, gwmodels.ArtifactRef{
		OUID: r.ouID, ArtifactUUID: bound.ArtifactUUID, Kind: gwmodels.KindMCPMapping,
		Handle: mcpProxyEnvArtifactHandle("github-tools", mcpImportEndpointHandle, r.env.String()),
	}, out.Deployed)
	require.Len(t, r.artifacts.MarkImportedCalls(), 1)
	assert.Equal(t, []uuid.UUID{created.P.UUID, bound.ArtifactUUID}, r.artifacts.MarkImportedCalls()[0].Ids)
	assert.Nil(t, r.artifacts.NameVersionTakenCalls()[0].Except)
	path := gwsecret.MCPEndpoint(created.P.UUID, mcpImportEndpointHandle)
	stored, err := r.secrets.Get(context.Background(), r.ouID, path)
	require.NoError(t, err)
	assert.Equal(t, mcpRawKey, stored)
	assert.NotContains(t, string(out.Content), mcpRawKey)
	assert.Contains(t, string(out.Content), path)
	assert.Contains(t, string(out.Content), "pushed.example.com", "the content is what the gateway runs")
}

// A newer push over an import replaces its configuration and endpoint, keeping its description and its binding's
// artifact; only what an import creates is marked.
func TestMCPImporterReplacesAnImport(t *testing.T) {
	r := newMCPImporterRepos(t)
	in := r.input(t, importerMCPSpec(rawMCPAuth()), true, writeFullMetadata)

	out, err := r.importer().apply(context.Background(), r.tx, in)

	require.NoError(t, err)
	assert.Empty(t, r.proxies.CreateCalls())
	assert.Empty(t, r.artifacts.MarkImportedCalls())
	require.Len(t, r.proxies.UpdateCalls(), 1)
	updated := r.proxies.UpdateCalls()[0].P
	assert.Equal(t, r.stored.UUID, updated.UUID)
	assert.Equal(t, "kept", updated.Description)
	assert.Equal(t, "GitHub Tools", updated.Configuration.Name)
	require.NotNil(t, updated.Configuration.Context)
	assert.Equal(t, "/github", *updated.Configuration.Context)
	require.Len(t, r.endpoints.DeleteEndpointCalls(), 1)
	assert.Equal(t, r.stored.Endpoints[0].UUID, r.endpoints.DeleteEndpointCalls()[0].EndpointUUID)
	require.Len(t, r.endpoints.AddEndpointEnvironmentCalls(), 1)
	assert.Equal(t, r.binding, r.endpoints.AddEndpointEnvironmentCalls()[0].Ee.ArtifactUUID)
	assert.Equal(t, &r.stored.UUID, r.artifacts.NameVersionTakenCalls()[0].Except)
	assert.Equal(t, r.binding, out.Deployed.ArtifactUUID)
	assert.NotContains(t, string(out.Content), mcpRawKey)
}

// The push is the gateway's whole configuration, so a credential it leaves out is not kept.
func TestMCPImporterDropsACredentialThePushLeavesOut(t *testing.T) {
	r := newMCPImporterRepos(t)
	path := gwsecret.MCPEndpoint(r.stored.UUID, mcpImportEndpointHandle)
	require.NoError(t, r.secrets.Put(context.Background(), r.ouID, path, "old-secret"))
	in := r.input(t, importerMCPSpec(nil), true, writeFullMetadata)

	out, err := r.importer().apply(context.Background(), r.tx, in)

	require.NoError(t, err)
	assert.Zero(t, r.secrets.Len())
	assert.Nil(t, r.endpoints.CreateEndpointCalls()[0].Endpoint.Configuration.Upstream.Auth)
	assert.NotContains(t, string(out.Content), `"auth"`)
}

// With a push no newer than the working copy, nothing is written. The deployment, recorded on the binding in the
// gateway's environment, is the push with the stored credential reference.
func TestMCPImporterWritesNothingForAnOlderPush(t *testing.T) {
	r := newMCPImporterRepos(t)
	r.stored = r.proxyBoundTo(r.env, gwmodels.OriginGatewayAPI)
	in := r.input(t, importerMCPSpec(rawMCPAuth()), true, skipWorkingCopy)

	out, err := r.importer().apply(context.Background(), r.tx, in)

	require.NoError(t, err)
	assert.Empty(t, r.proxies.CreateCalls())
	assert.Empty(t, r.proxies.UpdateCalls())
	assert.Empty(t, r.endpoints.DeleteEndpointCalls())
	assert.Empty(t, r.endpoints.CreateEndpointCalls())
	assert.Empty(t, r.artifacts.MarkImportedCalls())
	assert.Empty(t, r.artifacts.NameVersionTakenCalls())
	assert.Zero(t, r.secrets.Len())
	assert.Equal(t, gwmodels.ArtifactRef{
		OUID: r.ouID, ArtifactUUID: r.binding, Kind: gwmodels.KindMCPMapping,
		Handle: mcpProxyEnvArtifactHandle("github-tools", mcpImportEndpointHandle, r.env.String()),
	}, out.Deployed)
	assert.NotContains(t, string(out.Content), mcpRawKey)
	assert.Contains(t, string(out.Content), gwsecret.MCPEndpoint(r.stored.UUID, mcpImportEndpointHandle))
	assert.Contains(t, string(out.Content), "pushed.example.com", "the content is what the gateway runs")
}

// With no proxy of the handle, or no environment to look in, there is no binding to stand for it.
func TestMCPImporterDeployedWithoutAProxyOrEnvironment(t *testing.T) {
	r := newMCPImporterRepos(t)
	imp := r.importer()

	_, ok, err := imp.deployed(context.Background(), nil, r.input(t, importerMCPSpec(nil), false, writeFullMetadata))
	require.NoError(t, err)
	assert.False(t, ok)

	in := r.input(t, importerMCPSpec(nil), true, writeFullMetadata)
	in.EnvironmentID = uuid.Nil
	_, ok, err = imp.deployed(context.Background(), nil, in)
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Equal(t, gwmodels.KindMCPProxy, imp.artifactKind())
}

func TestNewArtifactImportServiceRegistersMCP(t *testing.T) {
	svc := NewArtifactImportService(nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)

	require.Contains(t, svc.importers, kindMCPProxy)
	assert.Equal(t, gwmodels.KindMCPProxy, svc.importers[kindMCPProxy].artifactKind())
}

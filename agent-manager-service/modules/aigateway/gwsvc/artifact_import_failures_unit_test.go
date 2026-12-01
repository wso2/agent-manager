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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

var errStoreDown = errors.New("store is down")

// stubKindImporter is a kind's importer whose apply and remove the test sets.
type stubKindImporter struct {
	kind             string
	applyFn          func(in importInput) (importOutput, error)
	removeFn         func(in importInput) error
	applied, removed int
}

func (s *stubKindImporter) artifactKind() string { return s.kind }

func (s *stubKindImporter) apply(_ context.Context, _ *gorm.DB, in importInput) (importOutput, error) {
	s.applied++
	return s.applyFn(in)
}

func (s *stubKindImporter) remove(_ context.Context, _ *gorm.DB, in importInput) error {
	s.removed++
	if s.removeFn == nil {
		return nil
	}
	return s.removeFn(in)
}

// gatewayArtifactsFunc adapts a func to GatewayArtifacts.
type gatewayArtifactsFunc func(ref gwmodels.ArtifactRef) (string, string, bool)

func (f gatewayArtifactsFunc) GatewayArtifact(ref gwmodels.ArtifactRef) (string, string, bool) {
	return f(ref)
}

// unwritableSecrets reads what it holds but refuses every write.
type unwritableSecrets struct{ *gwtest.Secrets }

func (unwritableSecrets) Put(context.Context, string, string, string) error { return errStoreDown }

func (s unwritableSecrets) In(*gorm.DB) modkit.Secrets { return s }

// importUnit is the import service over mocked repositories and a database that only begins and commits. Its
// provider importer deploys the unit's artifact, and every collaborator succeeds until a test makes one fail.
type importUnit struct {
	svc       *ArtifactImportService
	imports   *gwrepomocks.GatewayImportRepositoryMock
	deploys   *gwrepomocks.DeploymentRepositoryMock
	artifacts *gwrepomocks.ArtifactRepositoryMock
	gateways  *gwrepomocks.GatewayRepositoryMock
	templates *gwrepomocks.LLMProviderTemplateRepositoryMock
	provider  *stubKindImporter
	secrets   *gwtest.Secrets
	gw        *gwmodels.Gateway
	artifact  uuid.UUID
}

func newImportUnit(t *testing.T) *importUnit {
	t.Helper()
	u := &importUnit{
		gw:       &gwmodels.Gateway{UUID: uuid.New(), OUID: uuid.NewString(), Name: "edge"},
		artifact: uuid.New(),
		secrets:  gwtest.NewSecrets(),
	}
	u.imports = &gwrepomocks.GatewayImportRepositoryMock{
		GetByArtifactFunc: func(context.Context, string, uuid.UUID) (*gwmodels.GatewayImport, error) {
			return nil, nil //nolint:nilnil // no record
		},
		SaveFunc: func(context.Context, *gwmodels.GatewayImport) error { return nil },
	}
	u.imports.WithTxFunc = func(*gorm.DB) gwrepo.GatewayImportRepository { return u.imports }
	u.deploys = &gwrepomocks.DeploymentRepositoryMock{
		RecordImportedFunc: func(context.Context, *gorm.DB, gwmodels.Placement, *gwmodels.Deployment, time.Time) error {
			return nil
		},
		RecordImportRemovedFunc: func(context.Context, *gorm.DB, gwmodels.Placement, time.Time) error { return nil },
	}
	u.deploys.WithTxFunc = func(*gorm.DB) gwrepo.DeploymentRepository { return u.deploys }
	u.artifacts = &gwrepomocks.ArtifactRepositoryMock{
		GetByHandleFunc: func(string, string) (*gwmodels.Artifact, error) { return nil, gwerr.ErrArtifactNotFound },
		GetByUUIDFunc: func(id, ouID string) (*gwmodels.Artifact, error) {
			return &gwmodels.Artifact{UUID: uuid.MustParse(id), OUID: ouID, Kind: gwmodels.KindLLMProvider, Handle: "p1"}, nil
		},
	}
	u.artifacts.WithTxFunc = func(*gorm.DB) gwrepo.ArtifactRepository { return u.artifacts }
	u.gateways = &gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc: func(id string) (*gwmodels.Gateway, error) {
			if id == u.gw.UUID.String() {
				return u.gw, nil
			}
			return nil, gorm.ErrRecordNotFound
		},
	}
	u.gateways.WithTxFunc = func(*gorm.DB) gwrepo.GatewayRepository { return u.gateways }
	u.templates = &gwrepomocks.LLMProviderTemplateRepositoryMock{
		GetByHandleFunc: func(string, string) (*gwmodels.LLMProviderTemplate, error) { return nil, gorm.ErrRecordNotFound },
	}
	u.templates.WithTxFunc = func(*gorm.DB) gwrepo.LLMProviderTemplateRepository { return u.templates }
	u.provider = &stubKindImporter{kind: gwmodels.KindLLMProvider, applyFn: func(importInput) (importOutput, error) {
		return importOutput{
			ArtifactID: &u.artifact, DeployedArtifactID: &u.artifact, DeployedKind: gwmodels.KindLLMProvider,
			DeployedHandle: "p1", Content: []byte("kind: LlmProvider"),
		}, nil
	}}

	database, err := gorm.Open(postgres.New(postgres.Config{Conn: &noopTxPool{}}), &gorm.Config{DisableAutomaticPing: true})
	require.NoError(t, err)
	store := gwsecret.NewStore()
	store.Use(u.secrets)
	envID := uuid.NewString()
	u.svc = &ArtifactImportService{
		db: database, imports: u.imports, deployments: u.deploys, artifacts: u.artifacts, gateways: u.gateways,
		gatewayIDs: stubGatewayArtifacts{}, templates: NewLLMProviderTemplateService(u.templates, NewLLMTemplateStore(), nil),
		secrets: store,
		core: &gwtest.Core{GetEnvironmentFunc: func(context.Context, string, string) (*modkit.Environment, error) {
			return &modkit.Environment{ID: envID, Name: gwmodels.DefaultEnvironmentName}, nil
		}},
		importers: map[string]kindImporter{
			kindLLMProvider: u.provider,
			kindLLMProviderTemplate: &stubKindImporter{applyFn: func(importInput) (importOutput, error) {
				id := uuid.New()
				return importOutput{TemplateID: &id}, nil
			}},
		},
	}
	return u
}

// push imports items from the unit's gateway, with a context whose log the test reads.
func (u *importUnit) push(items ...ImportArtifactRequest) (ImportArtifactsResponse, string) {
	var logs bytes.Buffer
	ctx := logger.WithLogger(context.Background(), slog.New(slog.NewTextHandler(&logs, nil)))
	return u.svc.Import(ctx, u.gw.OUID, u.gw.UUID.String(), items), logs.String()
}

// pushedProvider is a provider named handle that the gateway pushes with status, deployed or removed now.
func pushedProvider(t *testing.T, handle, status string) ImportArtifactRequest {
	t.Helper()
	cfg, err := json.Marshal(map[string]any{
		"apiVersion": "gateway.api-platform.wso2.com/v1", "kind": kindLLMProvider,
		"metadata": map[string]any{"name": handle}, "spec": map[string]any{"context": "/" + handle},
	})
	require.NoError(t, err)
	now := time.Now().UTC()
	item := ImportArtifactRequest{DPID: uuid.NewString(), Configuration: cfg, Status: status, CreatedAt: now, UpdatedAt: now}
	if status == ImportStatusDeployed {
		item.DeployedAt = &now
	}
	return item
}

// importedRecord makes p1 a provider the unit's gateway imported, with deployed as its deployed artifact.
func (u *importUnit) importedRecord(deployed *uuid.UUID) *gwmodels.GatewayImport {
	rec := &gwmodels.GatewayImport{
		ID: uuid.New(), OrgID: u.gw.OUID, TargetKind: gwmodels.ImportTargetArtifact, TargetID: u.artifact,
		DeployedArtifactID: deployed, GatewayID: u.gw.UUID, ConfigHash: "older",
	}
	u.artifacts.GetByHandleFunc = func(string, string) (*gwmodels.Artifact, error) {
		return &gwmodels.Artifact{UUID: u.artifact, Kind: gwmodels.KindLLMProvider, Handle: "p1"}, nil
	}
	u.imports.GetByArtifactFunc = func(context.Context, string, uuid.UUID) (*gwmodels.GatewayImport, error) {
		copied := *rec
		return &copied, nil
	}
	return rec
}

var importFailed = ImportArtifactResult{Status: importStatusFailed, Error: importFailedMessage}

// Nothing is imported when the pushing gateway or its environment can't be read: every item fails with the cause
// only logged, and no importer runs.
func TestImportFailsEveryItemWhenTheGatewayLookupFails(t *testing.T) {
	for name, tc := range map[string]struct {
		gatewayErr error
		env        *modkit.Environment
		envErr     error
		want       string
	}{
		"gateway read":              {gatewayErr: errStoreDown, want: "failed to get gateway"},
		"environment read":          {envErr: errStoreDown, want: "failed to get the organization's environment"},
		"environment id not a UUID": {env: &modkit.Environment{ID: "env-1"}, want: "is not a UUID"},
	} {
		t.Run(name, func(t *testing.T) {
			u := newImportUnit(t)
			if tc.gatewayErr != nil {
				u.gateways.GetByUUIDFunc = func(string) (*gwmodels.Gateway, error) { return nil, tc.gatewayErr }
			}
			u.svc.core = &gwtest.Core{GetEnvironmentFunc: func(context.Context, string, string) (*modkit.Environment, error) {
				return tc.env, tc.envErr
			}}
			items := []ImportArtifactRequest{pushedProvider(t, "p1", ImportStatusDeployed), pushedProvider(t, "p2", ImportStatusDeployed)}

			resp, logs := u.push(items...)

			assert.Equal(t, 2, resp.Failed)
			for _, item := range items {
				assert.Equal(t, importFailed, resp.Artifacts[item.DPID])
			}
			assert.Contains(t, logs, tc.want)
			assert.Zero(t, u.provider.applied)
		})
	}
}

// A batch with nothing readable fails each item without reading the gateway.
func TestImportOfOnlyUnreadableItemsReadsNoGateway(t *testing.T) {
	u := newImportUnit(t)
	u.gateways.GetByUUIDFunc = nil // reading the gateway panics
	item := pushedProvider(t, "p1", ImportStatusDeployed)
	item.Configuration = json.RawMessage(`[1]`)

	resp, _ := u.push(item)

	assert.Equal(t, ImportArtifactResult{Status: importStatusFailed, Error: "configuration is not a JSON object"},
		resp.Artifacts[item.DPID])
	assert.Equal(t, 1, resp.Failed)
}

// An organization without an environment still imports; the importers get no environment and decide for themselves.
func TestImportWithoutAnEnvironmentPassesNone(t *testing.T) {
	u := newImportUnit(t)
	u.svc.core = &gwtest.Core{GetEnvironmentFunc: func(context.Context, string, string) (*modkit.Environment, error) {
		return nil, modkit.ErrNotFound
	}}
	var env uuid.UUID
	apply := u.provider.applyFn
	u.provider.applyFn = func(in importInput) (importOutput, error) {
		env = in.EnvironmentID
		return apply(in)
	}
	item := pushedProvider(t, "p1", ImportStatusDeployed)

	resp, _ := u.push(item)

	assert.Equal(t, ImportArtifactResult{ID: "p1", Status: ImportStatusDeployed}, resp.Artifacts[item.DPID])
	assert.Equal(t, uuid.Nil, env)
}

// The organization's hash key lives in the secret store. When it can't be read, stored or decoded, every item fails
// and no importer runs, so nothing is recorded under a hash that can't be checked later.
func TestImportFailsEveryItemWithoutTheHashKey(t *testing.T) {
	for name, tc := range map[string]struct {
		secrets func(t *testing.T, u *importUnit) modkit.Secrets // nil: no store behind the module's store
		want    string
	}{
		"store unavailable": {want: "get the hash key"},
		"key not stored": {
			secrets: func(_ *testing.T, u *importUnit) modkit.Secrets { return unwritableSecrets{u.secrets} },
			want:    "store the hash key: store is down",
		},
		"key not base64": {
			secrets: func(t *testing.T, u *importUnit) modkit.Secrets {
				require.NoError(t, u.secrets.Put(context.Background(), u.gw.OUID, gwsecret.ImportHashKey(), "not base64!"))
				return u.secrets
			},
			want: "the stored hash key is invalid",
		},
		"key empty": {
			secrets: func(t *testing.T, u *importUnit) modkit.Secrets {
				require.NoError(t, u.secrets.Put(context.Background(), u.gw.OUID, gwsecret.ImportHashKey(), ""))
				return u.secrets
			},
			want: "the stored hash key is invalid",
		},
	} {
		t.Run(name, func(t *testing.T) {
			u := newImportUnit(t)
			u.svc.secrets = gwsecret.NewStore()
			if tc.secrets != nil {
				u.svc.secrets.Use(tc.secrets(t, u))
			}
			item := pushedProvider(t, "p1", ImportStatusDeployed)

			resp, logs := u.push(item)

			assert.Equal(t, importFailed, resp.Artifacts[item.DPID])
			assert.Contains(t, logs, tc.want)
			assert.Zero(t, u.provider.applied)
		})
	}
}

// A lookup that fails while an item is matched to what AMP holds fails that item closed: it is neither applied nor
// recorded, and the batch's other items still import.
func TestImportFailsAnItemWhoseLookupFails(t *testing.T) {
	for name, tc := range map[string]struct {
		kind string
		fail func(u *importUnit)
		want string
	}{
		"artifact by handle": {
			kind: kindLLMProvider,
			fail: func(u *importUnit) {
				u.artifacts.GetByHandleFunc = func(handle, _ string) (*gwmodels.Artifact, error) {
					if handle == "bad" {
						return nil, errStoreDown
					}
					return nil, gwerr.ErrArtifactNotFound
				}
			},
			want: "failed to get artifact",
		},
		"template by handle": {
			kind: kindLLMProviderTemplate,
			fail: func(u *importUnit) {
				u.templates.GetByHandleFunc = func(handle, _ string) (*gwmodels.LLMProviderTemplate, error) {
					if handle == "bad" {
						return nil, errStoreDown
					}
					return nil, gorm.ErrRecordNotFound
				}
			},
			want: "failed to get template",
		},
		"import record": {
			kind: kindLLMProvider,
			fail: func(u *importUnit) {
				u.artifacts.GetByHandleFunc = func(handle, _ string) (*gwmodels.Artifact, error) {
					if handle == "bad" {
						return &gwmodels.Artifact{UUID: uuid.New(), Kind: gwmodels.KindLLMProvider, Handle: handle}, nil
					}
					return nil, gwerr.ErrArtifactNotFound
				}
				u.imports.GetByArtifactFunc = func(context.Context, string, uuid.UUID) (*gwmodels.GatewayImport, error) {
					return nil, errStoreDown
				}
			},
			want: "store is down",
		},
	} {
		t.Run(name, func(t *testing.T) {
			u := newImportUnit(t)
			tc.fail(u)
			bad := pushedItemOf(t, tc.kind, "bad")
			good := pushedProvider(t, "p1", ImportStatusDeployed)

			resp, logs := u.push(bad, good)

			assert.Equal(t, importFailed, resp.Artifacts[bad.DPID])
			assert.Equal(t, ImportArtifactResult{ID: "p1", Status: ImportStatusDeployed}, resp.Artifacts[good.DPID])
			assert.Contains(t, logs, tc.want)
			assert.Len(t, u.imports.SaveCalls(), 1, "only the good item is recorded")
		})
	}
}

// pushedItemOf is a deployed item of kind named handle.
func pushedItemOf(t *testing.T, kind, handle string) ImportArtifactRequest {
	t.Helper()
	item := pushedProvider(t, handle, ImportStatusDeployed)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(item.Configuration, &doc))
	doc["kind"] = kind
	cfg, err := json.Marshal(doc)
	require.NoError(t, err)
	item.Configuration = cfg
	return item
}

// A record naming another gateway passes to the pusher only when that gateway is gone. When the owner can't be read
// the push fails closed, and when the hand-over can't be saved nothing is applied.
func TestImportDoesNotAdoptWhenTheOwnerCannotBeRead(t *testing.T) {
	for name, tc := range map[string]struct {
		fail func(u *importUnit)
		want string
	}{
		"owner lookup": {
			fail: func(u *importUnit) {
				u.gateways.GetByUUIDFunc = func(id string) (*gwmodels.Gateway, error) {
					if id == u.gw.UUID.String() {
						return u.gw, nil
					}
					return nil, errStoreDown
				}
			},
			want: "failed to get the gateway that created",
		},
		"hand-over": {
			fail: func(u *importUnit) {
				u.imports.SaveFunc = func(context.Context, *gwmodels.GatewayImport) error { return errStoreDown }
			},
			want: "store is down",
		},
	} {
		t.Run(name, func(t *testing.T) {
			u := newImportUnit(t)
			u.importedRecord(&u.artifact).GatewayID = uuid.New() // a gateway the organization no longer has
			tc.fail(u)
			item := pushedProvider(t, "p1", ImportStatusDeployed)

			resp, logs := u.push(item)

			assert.Equal(t, importFailed, resp.Artifacts[item.DPID])
			assert.Contains(t, logs, tc.want)
			assert.Zero(t, u.provider.applied)
		})
	}
}

// A removal whose write fails fails the item, so the gateway pushes it again; the status row is not marked
// removed past the failure.
func TestImportFailsARemovalWhoseWriteFails(t *testing.T) {
	mapping := uuid.New()
	for name, tc := range map[string]struct {
		deployed func(u *importUnit) *uuid.UUID
		fail     func(u *importUnit)
		want     string
		marked   int // RecordImportRemoved calls
	}{
		"importer": {
			deployed: func(u *importUnit) *uuid.UUID { return &u.artifact },
			fail: func(u *importUnit) {
				u.provider.removeFn = func(importInput) error { return errStoreDown }
			},
			want: "store is down",
		},
		"status row": {
			deployed: func(u *importUnit) *uuid.UUID { return &u.artifact },
			fail: func(u *importUnit) {
				u.deploys.RecordImportRemovedFunc = func(context.Context, *gorm.DB, gwmodels.Placement, time.Time) error {
					return errStoreDown
				}
			},
			want: "store is down", marked: 1,
		},
		"record of a deleted deployment": {
			deployed: func(*importUnit) *uuid.UUID { return &mapping },
			fail: func(u *importUnit) {
				u.imports.SaveFunc = func(context.Context, *gwmodels.GatewayImport) error { return errStoreDown }
			},
			want: "store is down", marked: 1,
		},
		"deployed artifact": {
			deployed: func(u *importUnit) *uuid.UUID { return &u.artifact },
			fail: func(u *importUnit) {
				u.artifacts.GetByUUIDFunc = func(string, string) (*gwmodels.Artifact, error) { return nil, errStoreDown }
			},
			want: "failed to get deployed artifact", marked: 1,
		},
	} {
		t.Run(name, func(t *testing.T) {
			u := newImportUnit(t)
			u.importedRecord(tc.deployed(u))
			tc.fail(u)
			item := pushedProvider(t, "p1", ImportStatusUndeployed)

			resp, logs := u.push(item)

			assert.Equal(t, importFailed, resp.Artifacts[item.DPID])
			assert.Contains(t, logs, tc.want)
			assert.Len(t, u.deploys.RecordImportRemovedCalls(), tc.marked)
		})
	}
}

// A deploy whose write fails fails the item, and nothing after the failure is written.
func TestImportFailsADeployWhoseWriteFails(t *testing.T) {
	for name, tc := range map[string]struct {
		imported bool
		fail     func(u *importUnit)
		want     string
		saved    int
	}{
		"status row read": {
			imported: true,
			fail: func(u *importUnit) {
				u.deploys.GetStatusRecordFunc = func(context.Context, gwmodels.Placement) (*gwmodels.DeploymentStatusRecord, error) {
					return nil, errStoreDown
				}
			},
			want: "store is down",
		},
		"importer reports no target": {
			fail: func(u *importUnit) {
				u.provider.applyFn = func(importInput) (importOutput, error) { return importOutput{}, nil }
			},
			want: "the LlmProvider importer reported no template or artifact",
		},
		"deployment": {
			fail: func(u *importUnit) {
				u.deploys.RecordImportedFunc = func(context.Context, *gorm.DB, gwmodels.Placement, *gwmodels.Deployment, time.Time) error {
					return errStoreDown
				}
			},
			want: "store is down",
		},
		"record": {
			fail: func(u *importUnit) {
				u.imports.SaveFunc = func(context.Context, *gwmodels.GatewayImport) error { return errStoreDown }
			},
			want: "store is down", saved: 1,
		},
		"no gateway kind deploys it": {
			fail: func(u *importUnit) {
				u.svc.gatewayIDs = gatewayArtifactsFunc(func(gwmodels.ArtifactRef) (string, string, bool) { return "", "", false })
			},
			want: "no gateway kind deploys artifact kind", saved: 1,
		},
	} {
		t.Run(name, func(t *testing.T) {
			u := newImportUnit(t)
			if tc.imported {
				u.importedRecord(&u.artifact)
			}
			tc.fail(u)
			item := pushedProvider(t, "p1", ImportStatusDeployed)

			resp, logs := u.push(item)

			assert.Equal(t, importFailed, resp.Artifacts[item.DPID])
			assert.Contains(t, logs, tc.want)
			assert.Len(t, u.imports.SaveCalls(), tc.saved)
		})
	}
}

// A provider whose status row has gone redeploys on the next push, even with an unchanged configuration.
func TestImportRedeploysWhenTheStatusRowIsGone(t *testing.T) {
	u := newImportUnit(t)
	u.importedRecord(&u.artifact)
	u.deploys.GetStatusRecordFunc = func(context.Context, gwmodels.Placement) (*gwmodels.DeploymentStatusRecord, error) {
		return nil, nil //nolint:nilnil // no row
	}
	item := pushedProvider(t, "p1", ImportStatusDeployed)

	resp, _ := u.push(item)

	assert.Equal(t, ImportArtifactResult{ID: "p1", Status: ImportStatusDeployed}, resp.Artifacts[item.DPID])
	assert.Equal(t, 1, u.provider.applied)
	require.Len(t, u.deploys.RecordImportedCalls(), 1)
}

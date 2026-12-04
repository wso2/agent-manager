//go:build integration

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
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

// ampRefused is the result of a push named handle, the handle of an artifact AMP created.
func ampRefused(handle string) ImportArtifactResult {
	return failedWith(fmt.Sprintf(
		"an artifact named %q was created in Agent Manager; rename the gateway's artifact to import it", handle))
}

// importFixture is the import service over the test database, for a new organization with one mapped gateway. Its
// importers are recording fakes; an artifact kind's creates its artifact when AMP has none, and deploys it.
type importFixture struct {
	svc       *ArtifactImportService
	gdb       *gorm.DB
	gw        *gwmodels.Gateway
	artifacts gwrepo.ArtifactRepository
	importers map[string]*recordingImporter
	calls     []string
}

func newImportFixture(t *testing.T) *importFixture {
	t.Helper()
	gdb := db.GetDB()
	f := &importFixture{
		gdb: gdb, gw: gwtest.Gateway(t, gdb, dbtest.Org(t, gdb), gwmodels.GatewayRoleEgress),
		artifacts: gwrepo.NewArtifactRepo(gdb, nil), importers: map[string]*recordingImporter{},
	}
	f.svc = NewArtifactImportService(gdb, f.artifacts, gwrepo.NewDeploymentRepo(gdb), gwrepo.NewGatewayRepo(gdb),
		uuidGatewayArtifacts, nil, nil, nil, nil, nil, nil, nil, nil)
	for gatewayKind, artifactKind := range map[string]string{
		kindLLMProviderTemplate: "", kindLLMProvider: gwmodels.KindLLMProvider,
		kindLLMProxy: gwmodels.KindLLMProxy, kindMCPProxy: gwmodels.KindMCPProxy,
	} {
		imp := &recordingImporter{name: gatewayKind, kind: artifactKind, calls: &f.calls}
		if artifactKind == "" {
			imp.applyFn = func(_ *gorm.DB, in importInput) (importOutput, error) {
				return importOutput{ResultID: in.Handle}, nil
			}
		} else {
			imp.applyFn = f.createOrKeep(artifactKind, nil)
			imp.deployedFn = func(_ *gorm.DB, in importInput) (gwmodels.ArtifactRef, bool, error) {
				return artifactRef(in.Existing), true, nil
			}
		}
		f.importers[gatewayKind] = imp
		f.svc.importers[gatewayKind] = imp
	}
	return f
}

// createOrKeep deploys the item's existing artifact, or creates one of kind with id (a new id when nil).
func (f *importFixture) createOrKeep(kind string, id func() uuid.UUID) func(*gorm.DB, importInput) (importOutput, error) {
	return func(tx *gorm.DB, in importInput) (importOutput, error) {
		art := in.Existing
		if art == nil {
			art = &gwmodels.Artifact{
				UUID: uuid.New(), Handle: in.Handle, Name: in.Handle, Version: "v1", Kind: kind, OUID: in.OUID,
				Origin: gwmodels.OriginGatewayAPI,
			}
			if id != nil {
				art.UUID = id()
			}
			if err := f.artifacts.Create(tx, art); err != nil {
				return importOutput{}, err
			}
		}
		return importOutput{Deployed: artifactRef(art), Content: []byte("kind: " + kind)}, nil
	}
}

func artifactRef(a *gwmodels.Artifact) gwmodels.ArtifactRef {
	return gwmodels.ArtifactRef{OUID: a.OUID, ArtifactUUID: a.UUID, Kind: a.Kind, Handle: a.Handle}
}

// push imports items from the fixture's gateway and returns the response and what was logged.
func (f *importFixture) push(items ...ImportArtifactRequest) (ImportArtifactsResponse, string) {
	return f.pushAs(f.gw.OUID, items...)
}

func (f *importFixture) pushAs(ouID string, items ...ImportArtifactRequest) (ImportArtifactsResponse, string) {
	var logs bytes.Buffer
	ctx := logger.WithLogger(context.Background(), slog.New(slog.NewTextHandler(&logs, nil)))
	return f.svc.Import(ctx, ouID, f.gw.UUID.String(), items), logs.String()
}

// artifact is the organization's artifact named handle.
func (f *importFixture) artifact(t *testing.T, handle string) *gwmodels.Artifact {
	t.Helper()
	art, err := f.artifacts.GetByHandle(handle, f.gw.OUID)
	require.NoError(t, err)
	return art
}

// statusOnGateway is the artifact's status row on the fixture's gateway, or nil.
func (f *importFixture) statusOnGateway(t *testing.T, art *gwmodels.Artifact) *gwmodels.DeploymentStatusRecord {
	t.Helper()
	row, err := gwrepo.NewDeploymentRepo(f.gdb).GetStatusRecord(context.Background(),
		gwmodels.Placement{ArtifactRef: artifactRef(art), GatewayUUID: f.gw.UUID})
	require.NoError(t, err)
	return row
}

func (f *importFixture) deploymentCount(t *testing.T, art *gwmodels.Artifact) int64 {
	t.Helper()
	var n int64
	require.NoError(t, f.gdb.Model(&gwmodels.Deployment{}).Where("artifact_id = ?", art.UUID).Count(&n).Error)
	return n
}

func TestImportUnsupportedKindFailsOnlyThatItem(t *testing.T) {
	f := newImportFixture(t)
	api := importItem(t, "RestApi", "orders", ImportStatusDeployed)
	provider := importItem(t, kindLLMProvider, "p1", ImportStatusDeployed)

	resp, _ := f.push(api, provider)

	art := f.artifact(t, "p1")
	assert.Equal(t, ImportArtifactsResponse{Total: 2, Success: 1, Failed: 1, Artifacts: map[string]ImportArtifactResult{
		api.DPID:      failedWith(`kind "RestApi" is not supported by Agent Manager`),
		provider.DPID: {ID: art.UUID.String(), Status: ImportStatusDeployed, Origin: gwmodels.OriginGatewayAPI},
	}}, resp)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, f.statusOnGateway(t, art).Status)
}

// Templates go first, then providers, proxies and MCP proxies, so whatever an item refers to is imported before it.
// Items of one kind keep their order.
func TestImportOrdersKinds(t *testing.T) {
	f := newImportFixture(t)
	items := []ImportArtifactRequest{
		importItem(t, kindMCPProxy, "m1", ImportStatusDeployed),
		importItem(t, kindLLMProvider, "p-first", ImportStatusDeployed),
		importItem(t, kindLLMProxy, "x1", ImportStatusDeployed),
		importItem(t, "Agent", "a1", ImportStatusDeployed),
		importItem(t, kindLLMProvider, "p-second", ImportStatusDeployed),
		importItem(t, kindLLMProviderTemplate, "t1", ImportStatusDeployed),
	}

	resp, _ := f.push(items...)

	assert.Equal(t, 5, resp.Success)
	assert.Equal(t, []string{
		kindLLMProviderTemplate + ".apply", kindLLMProvider + ".apply", kindLLMProvider + ".apply",
		kindLLMProxy + ".apply", kindMCPProxy + ".apply",
	}, f.calls)
	providers := f.importers[kindLLMProvider].applied
	require.Len(t, providers, 2)
	assert.Equal(t, []string{"p-first", "p-second"}, []string{providers[0].Handle, providers[1].Handle})
}

// A handle names one artifact of any kind in the organization, so an artifact of another kind holding it fails the
// item and is left as it is.
func TestImportKindClash(t *testing.T) {
	f := newImportFixture(t)
	proxy := &gwmodels.Artifact{
		UUID: uuid.New(), Handle: "shared", Name: "shared", Version: "v1", Kind: gwmodels.KindLLMProxy, OUID: f.gw.OUID,
	}
	require.NoError(t, f.artifacts.Create(f.gdb, proxy))
	item := importItem(t, kindLLMProvider, "shared", ImportStatusDeployed)

	resp, _ := f.push(item)

	assert.Equal(t, failedWith(`an artifact named "shared" of kind "LlmProxy" already exists in Agent Manager`),
		resp.Artifacts[item.DPID])
	assert.Empty(t, f.importers[kindLLMProvider].applied)
	assert.Empty(t, f.importers[kindLLMProvider].asked)
	kept := f.artifact(t, "shared")
	assert.Equal(t, gwmodels.KindLLMProxy, kept.Kind)
	assert.Equal(t, gwmodels.OriginControlPlane, kept.Origin)
	assert.Nil(t, f.statusOnGateway(t, kept))
}

// The gateway removed something AMP never had: nothing to do, and no id to give back.
func TestImportUndeployedUnknownSucceedsWithNoID(t *testing.T) {
	f := newImportFixture(t)
	item := importItem(t, kindLLMProvider, "ghost", ImportStatusUndeployed)

	resp, _ := f.push(item)

	assert.Equal(t, ImportArtifactsResponse{Total: 1, Success: 1, Artifacts: map[string]ImportArtifactResult{
		item.DPID: {Status: ImportStatusUndeployed, Origin: gwmodels.OriginGatewayAPI},
	}}, resp)
	assert.Empty(t, f.importers[kindLLMProvider].applied)
	assert.Empty(t, f.importers[kindLLMProvider].asked)
	_, err := f.artifacts.GetByHandle("ghost", f.gw.OUID)
	require.Error(t, err)
}

// A gateway answers for its own organization only. Pushed under another, every item fails with the cause only logged.
func TestImportGatewayOfAnotherOrgFailsEveryItem(t *testing.T) {
	f := newImportFixture(t)
	other := dbtest.Org(t, f.gdb)
	items := []ImportArtifactRequest{
		importItem(t, kindLLMProvider, "p1", ImportStatusDeployed),
		importItem(t, kindLLMProviderTemplate, "t1", ImportStatusDeployed),
	}

	resp, logs := f.pushAs(other, items...)

	assert.Equal(t, ImportArtifactsResponse{Total: 2, Failed: 2, Artifacts: map[string]ImportArtifactResult{
		items[0].DPID: importFailed,
		items[1].DPID: importFailed,
	}}, resp)
	assert.Contains(t, logs, "is not in organization "+other)
	assert.Empty(t, f.calls)
	_, err := f.artifacts.GetByHandle("p1", other)
	require.Error(t, err)

	// The same push under the gateway's own organization imports.
	resp, _ = f.push(items...)
	assert.Equal(t, 2, resp.Success)
}

// A duplicate key means a concurrent push wrote the same row first. The item runs once more in a new transaction,
// and a second duplicate fails it.
func TestImportRetriesDuplicateKeyOnce(t *testing.T) {
	for name, collisions := range map[string]int{"then succeeds": 1, "twice": 2} {
		t.Run(name, func(t *testing.T) {
			f := newImportFixture(t)
			taken := &gwmodels.Artifact{
				UUID: uuid.New(), Handle: "taken-" + uuid.NewString()[:8], Name: "taken", Version: "v1",
				Kind: gwmodels.KindLLMProvider, OUID: f.gw.OUID,
			}
			require.NoError(t, f.artifacts.Create(f.gdb, taken))
			provider := f.importers[kindLLMProvider]
			// The first attempts insert under an id another row already holds.
			provider.applyFn = f.createOrKeep(gwmodels.KindLLMProvider, func() uuid.UUID {
				if len(provider.applied) <= collisions {
					return taken.UUID
				}
				return uuid.New()
			})
			item := importItem(t, kindLLMProvider, "p1", ImportStatusDeployed)

			resp, _ := f.push(item)

			assert.Len(t, provider.applied, 2)
			if collisions == 2 {
				assert.Equal(t, importFailed, resp.Artifacts[item.DPID])
				_, err := f.artifacts.GetByHandle("p1", f.gw.OUID)
				require.Error(t, err)
				return
			}
			art := f.artifact(t, "p1")
			assert.NotEqual(t, taken.UUID, art.UUID)
			assert.Equal(t, ImportArtifactResult{ID: art.UUID.String(), Status: ImportStatusDeployed, Origin: gwmodels.OriginGatewayAPI},
				resp.Artifacts[item.DPID])
			assert.Equal(t, gwmodels.DeploymentStatusDeployed, f.statusOnGateway(t, art).Status)
			assert.Equal(t, int64(1), f.deploymentCount(t, art))
		})
	}
}

// An error that is not an item error reaches the gateway as "import failed", and the log names the item without
// its configuration.
func TestImportGenericErrorText(t *testing.T) {
	f := newImportFixture(t)
	f.importers[kindLLMProvider].applyFn = func(*gorm.DB, importInput) (importOutput, error) {
		return importOutput{}, errors.New("the provider's upstream is unreachable")
	}
	item := importItem(t, kindLLMProvider, "p1", ImportStatusDeployed)
	item.Configuration = json.RawMessage(
		`{"kind":"LlmProvider","metadata":{"name":"p1"},"spec":{"upstream":{"auth":{"value":"sk-do-not-log"}}}}`)

	resp, logs := f.push(item)

	assert.Equal(t, importFailed, resp.Artifacts[item.DPID])
	assert.Contains(t, logs, "the provider's upstream is unreachable")
	assert.Contains(t, logs, item.DPID)
	assert.NotContains(t, logs, "sk-do-not-log")
}

// A push records the deployment and status on the pushing gateway. A repeat or an older push leaves the working
// copy and the deployments alone, a newer one writes both, and a removal marks the row UNDEPLOYED.
func TestImportRecordsStatusOnThePushingGateway(t *testing.T) {
	f := newImportFixture(t)
	provider := f.importers[kindLLMProvider]
	first := time.Date(2026, 11, 20, 10, 0, 0, 123456789, time.UTC) // finer than the database keeps
	push := func(status string, deployedAt time.Time, revision string) ImportArtifactResult {
		t.Helper()
		item := importItem(t, kindLLMProvider, "p1", status)
		item.DeployedAt, item.UpdatedAt = &deployedAt, deployedAt
		rev, err := json.Marshal(revision)
		require.NoError(t, err)
		item.Properties = map[string]json.RawMessage{"deploymentRevision": rev}
		resp, logs := f.push(item)
		require.Empty(t, resp.Artifacts[item.DPID].Error, logs)
		return resp.Artifacts[item.DPID]
	}

	res := push(ImportStatusDeployed, first, "r1")
	art := f.artifact(t, "p1")
	assert.Equal(t, art.UUID.String(), res.ID)
	assert.True(t, art.Imported())
	assert.Equal(t, writeFullMetadata, provider.applied[0].Mode)
	row := f.statusOnGateway(t, art)
	require.NotNil(t, row)
	assert.Equal(t, gwmodels.DeploymentStatusDeployed, row.Status)
	assert.Equal(t, int64(1), f.deploymentCount(t, art))

	push(ImportStatusDeployed, first, "r1")
	assert.Equal(t, skipWorkingCopy, provider.applied[1].Mode, "the same deployedAt is not newer")
	assert.Equal(t, int64(1), f.deploymentCount(t, art), "the same revision adds no deployment")

	push(ImportStatusDeployed, first.Add(-time.Hour), "r0")
	assert.Equal(t, skipWorkingCopy, provider.applied[2].Mode)
	assert.Equal(t, int64(1), f.deploymentCount(t, art), "an older push adds no deployment")

	push(ImportStatusFailed, first.Add(time.Hour), "r2")
	assert.Equal(t, writeFullMetadata, provider.applied[3].Mode)
	assert.Equal(t, int64(2), f.deploymentCount(t, art))
	assert.Equal(t, gwmodels.DeploymentStatusFailed, f.statusOnGateway(t, art).Status)

	res = push(ImportStatusUndeployed, first.Add(2*time.Hour), "")
	assert.Equal(t, art.UUID.String(), res.ID)
	assert.Len(t, provider.applied, 4, "a removal applies nothing")
	assert.Equal(t, gwmodels.DeploymentStatusUndeployed, f.statusOnGateway(t, art).Status)
	assert.Equal(t, "p1", f.artifact(t, "p1").Handle, "the artifact stays")
}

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
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwaudit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/logger"
)

func TestDecideMetadataWrite(t *testing.T) {
	base := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time {
		v := base.Add(d)
		return &v
	}
	for name, tc := range map[string]struct {
		isNew             bool
		origin            string
		current, incoming *time.Time
		want              metadataWriteMode
	}{
		"a new artifact":                        {isNew: true, origin: gwmodels.OriginControlPlane, want: writeFullMetadata},
		"AMP's own artifact":                    {origin: gwmodels.OriginControlPlane, current: at(0), incoming: at(time.Hour), want: skipWorkingCopy},
		"an import pushed newer":                {origin: gwmodels.OriginGatewayAPI, current: at(0), incoming: at(time.Second), want: writeFullMetadata},
		"an import pushed at the same time":     {origin: gwmodels.OriginGatewayAPI, current: at(0), incoming: at(0), want: skipWorkingCopy},
		"an import pushed older":                {origin: gwmodels.OriginGatewayAPI, current: at(0), incoming: at(-time.Second), want: skipWorkingCopy},
		"an import pushed with no time":         {origin: gwmodels.OriginGatewayAPI, current: at(0), want: skipWorkingCopy},
		"an import with no deployment yet":      {origin: gwmodels.OriginGatewayAPI, incoming: at(0), want: writeFullMetadata},
		"an import with neither time":           {origin: gwmodels.OriginGatewayAPI, want: skipWorkingCopy},
		"an import newer only below a µs":       {origin: gwmodels.OriginGatewayAPI, current: at(0), incoming: at(500 * time.Nanosecond), want: skipWorkingCopy},
		"an import newer by a µs":               {origin: gwmodels.OriginGatewayAPI, current: at(0), incoming: at(time.Microsecond), want: writeFullMetadata},
		"an artifact whose origin is not known": {origin: "", current: at(0), incoming: at(time.Hour), want: skipWorkingCopy},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, decideMetadataWrite(tc.isNew, tc.origin, tc.current, tc.incoming))
		})
	}

	// The same instant in another zone is not newer.
	zoned := base.In(time.FixedZone("IST", 5*3600+1800))
	assert.Equal(t, skipWorkingCopy, decideMetadataWrite(false, gwmodels.OriginGatewayAPI, at(0), &zoned))
}

func TestImportDeploymentStatus(t *testing.T) {
	for pushed, want := range map[string]gwmodels.DeploymentStatus{
		ImportStatusDeployed: gwmodels.DeploymentStatusDeployed,
		ImportStatusPending:  gwmodels.DeploymentStatusPending,
		ImportStatusFailed:   gwmodels.DeploymentStatusFailed,
	} {
		got, ok := importDeploymentStatus(pushed)
		assert.True(t, ok, pushed)
		assert.Equal(t, want, got, pushed)
	}
	for _, pushed := range []string{ImportStatusUndeployed, "", "DEPLOYED", "running"} {
		got, ok := importDeploymentStatus(pushed)
		assert.False(t, ok, pushed)
		assert.Empty(t, got, pushed)
	}
}

func TestImportRevision(t *testing.T) {
	deployedAt := time.Date(2026, 11, 20, 15, 30, 0, 123456789, time.FixedZone("IST", 5*3600+1800))
	const inUTC = "2026-11-20T10:00:00.123456789Z"
	revision := func(raw string) map[string]json.RawMessage {
		return map[string]json.RawMessage{"deploymentRevision": json.RawMessage(raw)}
	}
	for name, tc := range map[string]struct {
		props      map[string]json.RawMessage
		deployedAt *time.Time
		want       string
	}{
		"the gateway's revision":         {props: revision(`"rev-7"`), deployedAt: &deployedAt, want: "rev-7"},
		"no revision: deployedAt in UTC": {deployedAt: &deployedAt, want: inUTC},
		"an empty revision":              {props: revision(`""`), deployedAt: &deployedAt, want: inUTC},
		"a revision that is not text":    {props: revision(`7`), deployedAt: &deployedAt, want: inUTC},
		"a null revision":                {props: revision(`null`), deployedAt: &deployedAt, want: inUTC},
		"a revision that is not JSON":    {props: revision(`rev-7`), deployedAt: &deployedAt, want: inUTC},
		"neither":                        {props: map[string]json.RawMessage{"other": json.RawMessage(`"x"`)}, want: ""},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, importRevision(ImportArtifactRequest{Properties: tc.props, DeployedAt: tc.deployedAt}))
		})
	}
}

var errStoreDown = errors.New("store is down")

// recordingImporter is a kind's importer for tests. It records what it is asked, in the shared calls when set, and
// answers as the test sets.
type recordingImporter struct {
	name, kind string
	calls      *[]string
	applyFn    func(tx *gorm.DB, in importInput) (importOutput, error)
	deployedFn func(tx *gorm.DB, in importInput) (gwmodels.ArtifactRef, bool, error)
	applied    []importInput
	asked      []importInput // deployed calls
}

func (r *recordingImporter) artifactKind() string { return r.kind }

func (r *recordingImporter) apply(_ context.Context, tx *gorm.DB, in importInput) (importOutput, error) {
	r.applied = append(r.applied, in)
	if r.calls != nil {
		*r.calls = append(*r.calls, r.name+".apply")
	}
	if r.applyFn == nil {
		return importOutput{}, nil
	}
	return r.applyFn(tx, in)
}

func (r *recordingImporter) deployed(_ context.Context, tx *gorm.DB, in importInput) (gwmodels.ArtifactRef, bool, error) {
	r.asked = append(r.asked, in)
	if r.calls != nil {
		*r.calls = append(*r.calls, r.name+".deployed")
	}
	if r.deployedFn == nil {
		return gwmodels.ArtifactRef{}, false, nil
	}
	return r.deployedFn(tx, in)
}

// gatewayArtifactsFunc adapts a func to GatewayArtifacts.
type gatewayArtifactsFunc func(ref gwmodels.ArtifactRef) (string, string, bool)

func (f gatewayArtifactsFunc) GatewayArtifact(ref gwmodels.ArtifactRef) (string, string, bool) {
	return f(ref)
}

// uuidGatewayArtifacts names an artifact by its UUID, as AMP's LLM and MCP kinds do.
var uuidGatewayArtifacts = gatewayArtifactsFunc(func(ref gwmodels.ArtifactRef) (string, string, bool) {
	return ref.Kind, ref.ArtifactUUID.String(), true
})

// importItem is an item the gateway pushes for its own artifact of kind, named handle, with status. Anything but an
// undeployed item was deployed now.
func importItem(t *testing.T, kind, handle, status string) ImportArtifactRequest {
	t.Helper()
	cfg, err := json.Marshal(map[string]any{
		"apiVersion": "gateway.api-platform.wso2.com/v1", "kind": kind,
		"metadata": map[string]any{"name": handle}, "spec": map[string]any{"context": "/" + handle},
	})
	require.NoError(t, err)
	now := time.Now().UTC()
	item := ImportArtifactRequest{DPID: uuid.NewString(), Configuration: cfg, Status: status, CreatedAt: now, UpdatedAt: now}
	if status != ImportStatusUndeployed {
		item.DeployedAt = &now
	}
	return item
}

// failedWith is the result of an item that failed with msg, whatever status it was pushed with.
func failedWith(msg string) ImportArtifactResult {
	return ImportArtifactResult{Status: ImportStatusFailed, Origin: gwmodels.OriginGatewayAPI, Error: msg}
}

// importFailed is the result of an item whose cause was only logged.
var importFailed = failedWith(importFailedMessage)

// importUnit is the import service over mocked repositories and a database that only begins and commits. Its
// provider importer deploys the unit's artifact, and every collaborator succeeds until a test makes one fail.
type importUnit struct {
	svc       *ArtifactImportService
	deploys   *gwrepomocks.DeploymentRepositoryMock
	artifacts *gwrepomocks.ArtifactRepositoryMock
	gateways  *gwrepomocks.GatewayRepositoryMock
	provider  *recordingImporter
	template  *recordingImporter
	gw        *gwmodels.Gateway
	env       uuid.UUID
	artifact  uuid.UUID
}

func newImportUnit(t *testing.T) *importUnit {
	t.Helper()
	u := &importUnit{
		gw:  &gwmodels.Gateway{UUID: uuid.New(), OUID: uuid.NewString(), Name: "edge"},
		env: uuid.New(), artifact: uuid.New(),
	}
	u.deploys = &gwrepomocks.DeploymentRepositoryMock{
		LockStatusRowsFunc: func(context.Context, *gorm.DB, string, []uuid.UUID) error { return nil },
		LatestDeploymentTimeFunc: func(context.Context, *gorm.DB, string, uuid.UUID) (*time.Time, error) {
			return nil, nil //nolint:nilnil // no deployment
		},
		RecordImportedFunc: func(context.Context, *gorm.DB, gwmodels.Placement, *gwmodels.Deployment, gwmodels.DeploymentStatus, string) (bool, error) {
			return true, nil
		},
		RecordImportRemovedFunc: func(context.Context, *gorm.DB, gwmodels.Placement, time.Time) error { return nil },
	}
	u.artifacts = &gwrepomocks.ArtifactRepositoryMock{
		GetByHandleFunc: func(string, string) (*gwmodels.Artifact, error) { return nil, gwerr.ErrArtifactNotFound },
	}
	u.artifacts.WithTxFunc = func(*gorm.DB) gwrepo.ArtifactRepository { return u.artifacts }
	u.gateways = &gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc: func(id string) (*gwmodels.Gateway, error) {
			if id == u.gw.UUID.String() {
				return u.gw, nil
			}
			return nil, gorm.ErrRecordNotFound
		},
		GetEnvironmentMappingsByGatewayIDFunc: func(string) ([]gwmodels.GatewayEnvironmentMapping, error) {
			return []gwmodels.GatewayEnvironmentMapping{{GatewayUUID: u.gw.UUID, EnvironmentUUID: u.env}}, nil
		},
	}
	u.provider = &recordingImporter{
		name: kindLLMProvider, kind: gwmodels.KindLLMProvider,
		applyFn: func(_ *gorm.DB, in importInput) (importOutput, error) {
			return importOutput{Deployed: u.ref(in.Handle), Content: []byte("kind: LlmProvider")}, nil
		},
		deployedFn: func(_ *gorm.DB, in importInput) (gwmodels.ArtifactRef, bool, error) {
			return u.ref(in.Existing.Handle), true, nil
		},
	}
	u.template = &recordingImporter{
		name: kindLLMProviderTemplate,
		applyFn: func(_ *gorm.DB, in importInput) (importOutput, error) {
			return importOutput{ResultID: "tpl-" + in.Handle}, nil
		},
	}
	database, err := gorm.Open(postgres.New(postgres.Config{Conn: &noopTxPool{}}), &gorm.Config{DisableAutomaticPing: true})
	require.NoError(t, err)
	u.svc = &ArtifactImportService{
		db: database, artifacts: u.artifacts, deployments: u.deploys, gateways: u.gateways, gatewayIDs: uuidGatewayArtifacts,
		importers: map[string]kindImporter{kindLLMProvider: u.provider, kindLLMProviderTemplate: u.template},
	}
	return u
}

// ref is the provider artifact named handle that the unit's provider importer deploys.
func (u *importUnit) ref(handle string) gwmodels.ArtifactRef {
	return gwmodels.ArtifactRef{OUID: u.gw.OUID, ArtifactUUID: u.artifact, Kind: gwmodels.KindLLMProvider, Handle: handle}
}

// existing makes p1 the unit's provider artifact, created with origin.
func (u *importUnit) existing(origin string) *gwmodels.Artifact {
	art := &gwmodels.Artifact{UUID: u.artifact, OUID: u.gw.OUID, Kind: gwmodels.KindLLMProvider, Handle: "p1", Origin: origin}
	u.artifacts.GetByHandleFunc = func(handle, _ string) (*gwmodels.Artifact, error) {
		if handle == art.Handle {
			return art, nil
		}
		return nil, gwerr.ErrArtifactNotFound
	}
	return art
}

// push imports items from the unit's gateway, with a context whose log the test reads.
func (u *importUnit) push(items ...ImportArtifactRequest) (ImportArtifactsResponse, string) {
	var logs bytes.Buffer
	ctx := logger.WithLogger(context.Background(), slog.New(slog.NewTextHandler(&logs, nil)))
	return u.svc.Import(ctx, u.gw.OUID, u.gw.UUID.String(), items), logs.String()
}

// An item's after-commit work runs once the push may have answered, so it writes nothing to the push's audit record,
// though it keeps the request's other values, such as its logger. The same write on the push's context is recorded.
func TestImportAfterCommitLeavesThePushsAuditRecordAlone(t *testing.T) {
	u := newImportUnit(t)
	done := make(chan struct{})
	u.provider.applyFn = func(_ *gorm.DB, in importInput) (importOutput, error) {
		return importOutput{Deployed: u.ref(in.Handle), AfterCommit: func(ctx context.Context) {
			defer close(done)
			modkit.AuditResource(ctx, gwaudit.ResourceAPIKey, "k1", "minted-key")
			logger.GetLogger(ctx).Info("after commit ran")
		}}, nil
	}
	var logs bytes.Buffer
	ctx, record := scopedCtx(logger.WithLogger(context.Background(), slog.New(slog.NewTextHandler(&logs, nil))))
	const action = audit.Action("artifact:import")

	resp := u.svc.Import(ctx, u.gw.OUID, u.gw.UUID.String(), []ImportArtifactRequest{
		importItem(t, kindLLMProvider, "p1", ImportStatusDeployed),
	})
	require.Equal(t, 1, resp.Success, "%+v", resp)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the after-commit work never ran")
	}

	assert.Empty(t, record(action).ResourceType)
	assert.Contains(t, logs.String(), "after commit ran")
	modkit.AuditResource(ctx, gwaudit.ResourceAPIKey, "k1", "minted-key")
	assert.Equal(t, gwaudit.ResourceAPIKey, record(action).ResourceType)
}

// ctxTxPool refuses to begin on a cancelled context, as database/sql does.
type ctxTxPool struct{ noopTxPool }

func (p *ctxTxPool) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return p.noopTxPool.BeginTx(ctx, opts)
}

// A gateway that stops waiting can't resume the batch, so a push whose request is cancelled still imports every item.
func TestImportFinishesAPushWhoseRequestIsCancelled(t *testing.T) {
	u := newImportUnit(t)
	database, err := gorm.Open(postgres.New(postgres.Config{Conn: &ctxTxPool{}}), &gorm.Config{DisableAutomaticPing: true})
	require.NoError(t, err)
	u.svc.db = database
	var logs bytes.Buffer
	ctx, cancel := context.WithCancel(logger.WithLogger(context.Background(), slog.New(slog.NewTextHandler(&logs, nil))))
	cancel()

	resp := u.svc.Import(ctx, u.gw.OUID, u.gw.UUID.String(), []ImportArtifactRequest{
		importItem(t, kindLLMProvider, "p1", ImportStatusDeployed),
		importItem(t, kindLLMProvider, "p2", ImportStatusDeployed),
	})

	assert.Equal(t, 2, resp.Success, "%+v", resp)
	assert.NotContains(t, logs.String(), "Failed to import")
}

// Items that can't be read fail one by one with a text naming why, and a batch of only those never reads the gateway.
func TestImportOfOnlyUnreadableItemsReadsNoGateway(t *testing.T) {
	u := newImportUnit(t)
	u.gateways.GetByUUIDFunc = nil // reading the gateway panics
	notObject := importItem(t, kindLLMProvider, "p1", ImportStatusDeployed)
	notObject.Configuration = json.RawMessage(`[1]`)
	noName := importItem(t, kindLLMProvider, "", ImportStatusDeployed)
	unsupported := importItem(t, "RestApi", "r1", ImportStatusDeployed)
	badStatus := importItem(t, kindLLMProvider, "p2", "running")

	resp, _ := u.push(notObject, noName, unsupported, badStatus)

	assert.Equal(t, ImportArtifactsResponse{Total: 4, Failed: 4, Artifacts: map[string]ImportArtifactResult{
		notObject.DPID:   failedWith("configuration is not a JSON object"),
		noName.DPID:      failedWith("configuration has no metadata.name"),
		unsupported.DPID: failedWith(`kind "RestApi" is not supported by Agent Manager`),
		badStatus.DPID:   failedWith(`status "running" is not deployed, pending, failed or undeployed`),
	}}, resp)
	assert.Empty(t, u.provider.applied)
}

// Nothing is imported when the pushing gateway can't be loaded: every item fails with the cause only logged.
func TestImportFailsEveryItemWhenTheGatewayCannotBeLoaded(t *testing.T) {
	for name, tc := range map[string]struct {
		fail func(u *importUnit)
		want string
	}{
		"gateway read": {
			fail: func(u *importUnit) {
				u.gateways.GetByUUIDFunc = func(string) (*gwmodels.Gateway, error) { return nil, errStoreDown }
			},
			want: "failed to get gateway",
		},
		"gateway missing": {
			fail: func(u *importUnit) {
				u.gateways.GetByUUIDFunc = func(string) (*gwmodels.Gateway, error) { return nil, gorm.ErrRecordNotFound }
			},
			want: "record not found",
		},
		"gateway of another organization": {
			fail: func(u *importUnit) { u.gw.OUID = uuid.NewString() },
			want: "is not in organization",
		},
		"environments read": {
			fail: func(u *importUnit) {
				u.gateways.GetEnvironmentMappingsByGatewayIDFunc = func(string) ([]gwmodels.GatewayEnvironmentMapping, error) {
					return nil, errStoreDown
				}
			},
			want: "failed to get the gateway's environments",
		},
	} {
		t.Run(name, func(t *testing.T) {
			u := newImportUnit(t)
			ouID := u.gw.OUID
			tc.fail(u)
			items := []ImportArtifactRequest{
				importItem(t, kindLLMProvider, "p1", ImportStatusDeployed),
				importItem(t, kindLLMProviderTemplate, "t1", ImportStatusUndeployed),
			}
			var logs bytes.Buffer
			ctx := logger.WithLogger(context.Background(), slog.New(slog.NewTextHandler(&logs, nil)))

			resp := u.svc.Import(ctx, ouID, u.gw.UUID.String(), items)

			assert.Equal(t, 2, resp.Failed)
			assert.Equal(t, importFailed, resp.Artifacts[items[0].DPID])
			assert.Equal(t, importFailed, resp.Artifacts[items[1].DPID])
			assert.Contains(t, logs.String(), tc.want)
			assert.Empty(t, u.provider.applied)
			assert.Empty(t, u.template.applied)
		})
	}
}

// Each importer gets the gateway and the environment it serves: its first mapping, or none.
func TestImportPassesTheGatewayAndItsEnvironment(t *testing.T) {
	u := newImportUnit(t)
	item := importItem(t, kindLLMProvider, "p1", ImportStatusDeployed)

	resp, _ := u.push(item)

	assert.Equal(t, ImportArtifactsResponse{Total: 1, Success: 1, Artifacts: map[string]ImportArtifactResult{
		item.DPID: {ID: u.artifact.String(), Status: ImportStatusDeployed, Origin: gwmodels.OriginGatewayAPI},
	}}, resp)
	require.Len(t, u.provider.applied, 1)
	in := u.provider.applied[0]
	assert.Equal(t, u.gw.OUID, in.OUID)
	assert.Same(t, u.gw, in.Gateway)
	assert.Equal(t, u.env, in.EnvironmentID)
	assert.Equal(t, "p1", in.Handle)
	assert.JSONEq(t, string(item.Configuration), string(in.Config))
	assert.Equal(t, item.DeployedAt, in.DeployedAt)
	assert.Nil(t, in.Existing)
	assert.Equal(t, writeFullMetadata, in.Mode)

	u.gateways.GetEnvironmentMappingsByGatewayIDFunc = func(string) ([]gwmodels.GatewayEnvironmentMapping, error) {
		return []gwmodels.GatewayEnvironmentMapping{}, nil
	}
	u.push(importItem(t, kindLLMProvider, "p2", ImportStatusDeployed))
	require.Len(t, u.provider.applied, 2)
	assert.Equal(t, uuid.Nil, u.provider.applied[1].EnvironmentID)
}

// A deployed item records its deployment and status on the pushing gateway: the pushed status, deployedAt as the
// deployment's time and the gateway's revision.
func TestImportRecordsTheDeployedArtifact(t *testing.T) {
	for status, want := range map[string]gwmodels.DeploymentStatus{
		ImportStatusDeployed: gwmodels.DeploymentStatusDeployed,
		ImportStatusPending:  gwmodels.DeploymentStatusPending,
		ImportStatusFailed:   gwmodels.DeploymentStatusFailed,
	} {
		t.Run(status, func(t *testing.T) {
			u := newImportUnit(t)
			item := importItem(t, kindLLMProvider, "p1", status)
			deployedAt := time.Date(2026, 11, 20, 15, 30, 0, 0, time.FixedZone("IST", 5*3600+1800))
			item.DeployedAt = &deployedAt
			item.Properties = map[string]json.RawMessage{"deploymentRevision": json.RawMessage(`"rev-1"`)}

			resp, _ := u.push(item)

			assert.Equal(t, ImportArtifactResult{ID: u.artifact.String(), Status: status, Origin: gwmodels.OriginGatewayAPI},
				resp.Artifacts[item.DPID])
			calls := u.deploys.RecordImportedCalls()
			require.Len(t, calls, 1)
			assert.Equal(t, gwmodels.Placement{ArtifactRef: u.ref("p1"), GatewayUUID: u.gw.UUID}, calls[0].Placement)
			assert.Equal(t, []byte("kind: LlmProvider"), calls[0].Deployment.Content)
			assert.Equal(t, deployedAt.UTC(), calls[0].Deployment.CreatedAt)
			assert.Equal(t, time.UTC, calls[0].Deployment.CreatedAt.Location())
			assert.Equal(t, want, calls[0].Status)
			assert.Equal(t, "rev-1", calls[0].Revision)
			assert.Empty(t, u.deploys.LockStatusRowsCalls(), "a new artifact has no rows to lock")
			assert.Empty(t, u.deploys.LatestDeploymentTimeCalls())
		})
	}
}

// An item the gateway reports without a deployment time is recorded as deployed now, with no revision.
func TestImportRecordsAnUndatedPushAsNow(t *testing.T) {
	u := newImportUnit(t)
	item := importItem(t, kindLLMProvider, "p1", ImportStatusFailed)
	item.DeployedAt = nil
	before := time.Now().UTC().Truncate(time.Microsecond)

	u.push(item)

	calls := u.deploys.RecordImportedCalls()
	require.Len(t, calls, 1)
	assert.WithinRange(t, calls[0].Deployment.CreatedAt, before, time.Now().UTC())
	assert.Empty(t, calls[0].Revision)
}

// An import's status rows are locked before its deployments are read, and the write mode follows from how its
// latest deployment compares with the push.
func TestImportChoosesTheWriteMode(t *testing.T) {
	pushedAt := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	older, newer := pushedAt.Add(-time.Minute), pushedAt.Add(time.Minute)
	for name, tc := range map[string]struct {
		latest     *time.Time
		noDeployed bool // the importer finds no deployed artifact
		want       metadataWriteMode
		reads      bool // LatestDeploymentTime is read
	}{
		"deployed before":     {latest: &older, want: writeFullMetadata, reads: true},
		"deployed since":      {latest: &newer, want: skipWorkingCopy, reads: true},
		"with no deployments": {want: writeFullMetadata, reads: true},
		"deployed nowhere":    {noDeployed: true, want: writeFullMetadata},
	} {
		t.Run(name, func(t *testing.T) {
			u := newImportUnit(t)
			art := u.existing(gwmodels.OriginGatewayAPI)
			binding := uuid.New() // the artifact the status row belongs to, apart from the one named
			var steps []string
			u.provider.calls = &steps
			u.provider.deployedFn = func(*gorm.DB, importInput) (gwmodels.ArtifactRef, bool, error) {
				if tc.noDeployed {
					return gwmodels.ArtifactRef{}, false, nil
				}
				return gwmodels.ArtifactRef{OUID: art.OUID, ArtifactUUID: binding, Kind: gwmodels.KindMCPMapping, Handle: "b1"}, true, nil
			}
			u.deploys.LockStatusRowsFunc = func(context.Context, *gorm.DB, string, []uuid.UUID) error {
				steps = append(steps, "lock")
				return nil
			}
			u.deploys.LatestDeploymentTimeFunc = func(context.Context, *gorm.DB, string, uuid.UUID) (*time.Time, error) {
				steps = append(steps, "latest")
				return tc.latest, nil
			}
			item := importItem(t, kindLLMProvider, "p1", ImportStatusDeployed)
			item.DeployedAt = &pushedAt

			resp, _ := u.push(item)

			assert.Empty(t, resp.Artifacts[item.DPID].Error)
			require.Len(t, u.provider.applied, 1)
			assert.Equal(t, tc.want, u.provider.applied[0].Mode)
			assert.Same(t, art, u.provider.applied[0].Existing)
			locks := u.deploys.LockStatusRowsCalls()
			require.Len(t, locks, 1)
			assert.Equal(t, u.gw.OUID, locks[0].OuID)
			wantSteps := []string{kindLLMProvider + ".deployed", "lock", kindLLMProvider + ".apply"}
			if tc.noDeployed {
				assert.Equal(t, []uuid.UUID{art.UUID}, locks[0].ArtifactUUIDs, "with no deployed artifact, the named one")
			} else {
				assert.Equal(t, []uuid.UUID{binding}, locks[0].ArtifactUUIDs)
			}
			if tc.reads {
				wantSteps = []string{kindLLMProvider + ".deployed", "lock", "latest", kindLLMProvider + ".apply"}
				require.Len(t, u.deploys.LatestDeploymentTimeCalls(), 1)
				assert.Equal(t, binding, u.deploys.LatestDeploymentTimeCalls()[0].ArtifactUUID)
			} else {
				assert.Empty(t, u.deploys.LatestDeploymentTimeCalls())
			}
			assert.Equal(t, wantSteps, steps)
		})
	}
}

// ampArtifactRefused is the error a push gets for the handle of p1, an artifact AMP created.
const ampArtifactRefused = `an artifact named "p1" was created in Agent Manager; rename the gateway's artifact to import it`

// A deployed, pending or failed push of a handle AMP created fails, and nothing of that artifact is read, locked or
// recorded. The same push of an import's handle is recorded, so the empty calls mean something.
func TestImportRefusesTheHandleOfAnAMPArtifact(t *testing.T) {
	for _, status := range []string{ImportStatusDeployed, ImportStatusPending, ImportStatusFailed} {
		t.Run(status, func(t *testing.T) {
			u := newImportUnit(t)
			art := u.existing(gwmodels.OriginControlPlane)
			item := importItem(t, kindLLMProvider, "p1", status)

			resp, logs := u.push(item)

			assert.Equal(t, ImportArtifactsResponse{Total: 1, Failed: 1, Artifacts: map[string]ImportArtifactResult{
				item.DPID: failedWith(ampArtifactRefused),
			}}, resp)
			assert.Empty(t, logs, "the refusal goes to the gateway, not the log")
			assert.Empty(t, u.provider.asked)
			assert.Empty(t, u.provider.applied)
			assert.Empty(t, u.deploys.LockStatusRowsCalls())
			assert.Empty(t, u.deploys.LatestDeploymentTimeCalls())
			assert.Empty(t, u.deploys.RecordImportedCalls())

			art.Origin = gwmodels.OriginGatewayAPI
			resp, _ = u.push(item)
			assert.Equal(t, 1, resp.Success)
			assert.Len(t, u.deploys.RecordImportedCalls(), 1)
		})
	}
}

// The gateway removing its own artifact of such a handle succeeds with no id and changes nothing, as for a handle
// AMP doesn't have: a refused removal would be retried for good. The same removal of an import's handle is recorded.
func TestImportUndeployedOfAnAMPArtifactsHandleChangesNothing(t *testing.T) {
	u := newImportUnit(t)
	art := u.existing(gwmodels.OriginControlPlane)
	item := importItem(t, kindLLMProvider, "p1", ImportStatusUndeployed)

	resp, _ := u.push(item)

	assert.Equal(t, ImportArtifactsResponse{Total: 1, Success: 1, Artifacts: map[string]ImportArtifactResult{
		item.DPID: {Status: ImportStatusUndeployed, Origin: gwmodels.OriginGatewayAPI},
	}}, resp)
	assert.Empty(t, u.provider.asked)
	assert.Empty(t, u.deploys.LockStatusRowsCalls())
	assert.Empty(t, u.deploys.RecordImportRemovedCalls())

	art.Origin = gwmodels.OriginGatewayAPI
	resp, _ = u.push(item)
	assert.Equal(t, u.artifact.String(), resp.Artifacts[item.DPID].ID)
	assert.Len(t, u.deploys.RecordImportRemovedCalls(), 1)
}

// A handle another kind holds keeps its own message. Its removal is refused only when the artifact is an import:
// AMP's own artifact is not the gateway's, of whatever kind.
func TestImportKindClashKeepsItsMessage(t *testing.T) {
	clash := failedWith(`an artifact named "p1" of kind "LlmProxy" already exists in Agent Manager`)
	removed := ImportArtifactResult{Status: ImportStatusUndeployed, Origin: gwmodels.OriginGatewayAPI}
	for name, tc := range map[string]struct {
		origin, status string
		want           ImportArtifactResult
	}{
		"AMP's, deployed":       {gwmodels.OriginControlPlane, ImportStatusDeployed, clash},
		"AMP's, removed":        {gwmodels.OriginControlPlane, ImportStatusUndeployed, removed},
		"an import's, deployed": {gwmodels.OriginGatewayAPI, ImportStatusDeployed, clash},
		"an import's, removed":  {gwmodels.OriginGatewayAPI, ImportStatusUndeployed, clash},
	} {
		t.Run(name, func(t *testing.T) {
			u := newImportUnit(t)
			item := importItem(t, kindLLMProvider, "p1", tc.status)
			u.artifacts.GetByHandleFunc = func(string, string) (*gwmodels.Artifact, error) {
				return &gwmodels.Artifact{Handle: "p1", Kind: gwmodels.KindLLMProxy, Origin: tc.origin}, nil
			}

			resp, _ := u.push(item)

			assert.Equal(t, tc.want, resp.Artifacts[item.DPID])
			assert.Empty(t, u.deploys.LockStatusRowsCalls())
			assert.Empty(t, u.deploys.RecordImportRemovedCalls())
		})
	}
}

// A template is not an artifact: nothing is looked up or recorded, and the importer's id is the result.
func TestImportTemplateIsNotLookedUp(t *testing.T) {
	u := newImportUnit(t)
	u.artifacts.GetByHandleFunc = nil // looking up an artifact panics
	item := importItem(t, kindLLMProviderTemplate, "t1", ImportStatusDeployed)

	resp, _ := u.push(item)

	assert.Equal(t, ImportArtifactResult{ID: "tpl-t1", Status: ImportStatusDeployed, Origin: gwmodels.OriginGatewayAPI},
		resp.Artifacts[item.DPID])
	require.Len(t, u.template.applied, 1)
	assert.Nil(t, u.template.applied[0].Existing)
	assert.Equal(t, writeFullMetadata, u.template.applied[0].Mode)
	assert.Empty(t, u.template.asked)
	assert.Empty(t, u.deploys.RecordImportedCalls())
	assert.Empty(t, u.deploys.LockStatusRowsCalls())
}

// An undeployed item marks the gateway's status row of what is deployed UNDEPLOYED, at the gateway's updatedAt, and
// applies nothing.
func TestImportUndeployedMarksTheDeployedArtifact(t *testing.T) {
	u := newImportUnit(t)
	u.existing(gwmodels.OriginGatewayAPI)
	item := importItem(t, kindLLMProvider, "p1", ImportStatusUndeployed)

	resp, _ := u.push(item)

	assert.Equal(t, ImportArtifactResult{ID: u.artifact.String(), Status: ImportStatusUndeployed, Origin: gwmodels.OriginGatewayAPI},
		resp.Artifacts[item.DPID])
	assert.Empty(t, u.provider.applied)
	removed := u.deploys.RecordImportRemovedCalls()
	require.Len(t, removed, 1)
	assert.Equal(t, gwmodels.Placement{ArtifactRef: u.ref("p1"), GatewayUUID: u.gw.UUID}, removed[0].Placement)
	assert.Equal(t, item.UpdatedAt, removed[0].PerformedAt)
	require.Len(t, u.deploys.LockStatusRowsCalls(), 1)
	assert.Equal(t, []uuid.UUID{u.artifact}, u.deploys.LockStatusRowsCalls()[0].ArtifactUUIDs)
	assert.Empty(t, u.deploys.RecordImportedCalls())
}

// A removal the gateway reports without updatedAt is recorded as made now, in UTC.
func TestImportUndeployedWithoutUpdatedAtIsRemovedNow(t *testing.T) {
	u := newImportUnit(t)
	u.existing(gwmodels.OriginGatewayAPI)
	item := importItem(t, kindLLMProvider, "p1", ImportStatusUndeployed)
	item.UpdatedAt = time.Time{}
	before := time.Now().UTC()

	resp, _ := u.push(item)

	assert.Empty(t, resp.Artifacts[item.DPID].Error)
	removed := u.deploys.RecordImportRemovedCalls()
	require.Len(t, removed, 1)
	assert.WithinRange(t, removed[0].PerformedAt, before, time.Now().UTC())
	assert.Equal(t, time.UTC, removed[0].PerformedAt.Location())
}

// An undeployed item for an artifact AMP doesn't have, or that is deployed nowhere, succeeds with no id.
func TestImportUndeployedWithNothingDeployedHasNoID(t *testing.T) {
	t.Run("unknown", func(t *testing.T) {
		u := newImportUnit(t)
		item := importItem(t, kindLLMProvider, "p1", ImportStatusUndeployed)

		resp, _ := u.push(item)

		assert.Equal(t, ImportArtifactResult{Status: ImportStatusUndeployed, Origin: gwmodels.OriginGatewayAPI}, resp.Artifacts[item.DPID])
		assert.Empty(t, u.provider.asked)
		assert.Empty(t, u.deploys.LockStatusRowsCalls())
	})
	t.Run("deployed nowhere", func(t *testing.T) {
		u := newImportUnit(t)
		u.existing(gwmodels.OriginGatewayAPI)
		u.provider.deployedFn = func(*gorm.DB, importInput) (gwmodels.ArtifactRef, bool, error) {
			return gwmodels.ArtifactRef{}, false, nil
		}
		item := importItem(t, kindLLMProvider, "p1", ImportStatusUndeployed)

		resp, _ := u.push(item)

		assert.Equal(t, ImportArtifactResult{Status: ImportStatusUndeployed, Origin: gwmodels.OriginGatewayAPI}, resp.Artifacts[item.DPID])
		assert.Empty(t, u.deploys.RecordImportRemovedCalls())
	})
}

// A step that fails fails its item, with the cause logged and the gateway told only that the import failed.
func TestImportFailsAnItemWhoseStepFails(t *testing.T) {
	for name, tc := range map[string]struct {
		status   string
		existing bool
		fail     func(u *importUnit)
		want     string
	}{
		"artifact lookup": {
			fail: func(u *importUnit) {
				u.artifacts.GetByHandleFunc = func(string, string) (*gwmodels.Artifact, error) { return nil, errStoreDown }
			},
			want: "failed to get artifact: store is down",
		},
		"deployed lookup": {
			existing: true,
			fail: func(u *importUnit) {
				u.provider.deployedFn = func(*gorm.DB, importInput) (gwmodels.ArtifactRef, bool, error) {
					return gwmodels.ArtifactRef{}, false, errStoreDown
				}
			},
			want: "store is down",
		},
		"status row lock": {
			existing: true,
			fail: func(u *importUnit) {
				u.deploys.LockStatusRowsFunc = func(context.Context, *gorm.DB, string, []uuid.UUID) error { return errStoreDown }
			},
			want: "store is down",
		},
		"latest deployment": {
			existing: true,
			fail: func(u *importUnit) {
				u.deploys.LatestDeploymentTimeFunc = func(context.Context, *gorm.DB, string, uuid.UUID) (*time.Time, error) {
					return nil, errStoreDown
				}
			},
			want: "store is down",
		},
		"apply": {
			fail: func(u *importUnit) {
				u.provider.applyFn = func(*gorm.DB, importInput) (importOutput, error) { return importOutput{}, errStoreDown }
			},
			want: "store is down",
		},
		"deployment record": {
			fail: func(u *importUnit) {
				u.deploys.RecordImportedFunc = func(context.Context, *gorm.DB, gwmodels.Placement, *gwmodels.Deployment, gwmodels.DeploymentStatus, string) (bool, error) {
					return false, errStoreDown
				}
			},
			want: "store is down",
		},
		"no gateway kind deploys it": {
			fail: func(u *importUnit) {
				u.svc.gatewayIDs = gatewayArtifactsFunc(func(gwmodels.ArtifactRef) (string, string, bool) { return "", "", false })
			},
			want: `no gateway kind deploys artifact kind \"LlmProvider\"`,
		},
		"removal": {
			status: ImportStatusUndeployed, existing: true,
			fail: func(u *importUnit) {
				u.deploys.RecordImportRemovedFunc = func(context.Context, *gorm.DB, gwmodels.Placement, time.Time) error {
					return errStoreDown
				}
			},
			want: "store is down",
		},
		"removal's gateway id": {
			status: ImportStatusUndeployed, existing: true,
			fail: func(u *importUnit) {
				u.svc.gatewayIDs = gatewayArtifactsFunc(func(gwmodels.ArtifactRef) (string, string, bool) { return "", "", false })
			},
			want: "no gateway kind deploys artifact kind",
		},
		"removal's deployed lookup": {
			status: ImportStatusUndeployed, existing: true,
			fail: func(u *importUnit) {
				u.provider.deployedFn = func(*gorm.DB, importInput) (gwmodels.ArtifactRef, bool, error) {
					return gwmodels.ArtifactRef{}, false, errStoreDown
				}
			},
			want: "store is down",
		},
		"removal's lock": {
			status: ImportStatusUndeployed, existing: true,
			fail: func(u *importUnit) {
				u.deploys.LockStatusRowsFunc = func(context.Context, *gorm.DB, string, []uuid.UUID) error { return errStoreDown }
			},
			want: "store is down",
		},
	} {
		t.Run(name, func(t *testing.T) {
			u := newImportUnit(t)
			if tc.existing {
				u.existing(gwmodels.OriginGatewayAPI)
			}
			tc.fail(u)
			status := tc.status
			if status == "" {
				status = ImportStatusDeployed
			}
			item := importItem(t, kindLLMProvider, "p1", status)

			resp, logs := u.push(item)

			assert.Equal(t, ImportArtifactsResponse{Total: 1, Failed: 1, Artifacts: map[string]ImportArtifactResult{
				item.DPID: importFailed,
			}}, resp)
			assert.Contains(t, logs, tc.want)
			assert.Contains(t, logs, item.DPID)
		})
	}
}

// One item's failure leaves the batch's other items alone.
func TestImportFailureOfOneItemKeepsTheOthers(t *testing.T) {
	u := newImportUnit(t)
	apply := u.provider.applyFn
	u.provider.applyFn = func(tx *gorm.DB, in importInput) (importOutput, error) {
		if in.Handle == "bad" {
			return importOutput{}, errStoreDown
		}
		return apply(tx, in)
	}
	bad := importItem(t, kindLLMProvider, "bad", ImportStatusDeployed)
	good := importItem(t, kindLLMProvider, "good", ImportStatusDeployed)

	resp, _ := u.push(bad, good)

	assert.Equal(t, ImportArtifactsResponse{Total: 2, Success: 1, Failed: 1, Artifacts: map[string]ImportArtifactResult{
		bad.DPID:  importFailed,
		good.DPID: {ID: u.artifact.String(), Status: ImportStatusDeployed, Origin: gwmodels.OriginGatewayAPI},
	}}, resp)
}

// A failed item's status is "failed" whatever status it was pushed with; an imported item keeps its pushed status.
func TestImportFailedItemsReportFailed(t *testing.T) {
	u := newImportUnit(t)
	u.existing(gwmodels.OriginGatewayAPI)
	u.deploys.RecordImportRemovedFunc = func(context.Context, *gorm.DB, gwmodels.Placement, time.Time) error {
		return errStoreDown
	}
	apply := u.provider.applyFn
	u.provider.applyFn = func(tx *gorm.DB, in importInput) (importOutput, error) {
		if in.Handle == "p1" {
			return importOutput{}, errStoreDown
		}
		return apply(tx, in)
	}
	failedPending := importItem(t, kindLLMProvider, "p1", ImportStatusPending)
	failedRemoval := importItem(t, kindLLMProvider, "p1", ImportStatusUndeployed)
	unreadable := importItem(t, kindLLMProvider, "p1", ImportStatusDeployed)
	unreadable.Configuration = json.RawMessage(`[1]`)
	imported := importItem(t, kindLLMProvider, "p2", ImportStatusPending)

	resp, _ := u.push(failedPending, failedRemoval, unreadable, imported)

	for _, item := range []ImportArtifactRequest{failedPending, failedRemoval, unreadable} {
		assert.Equal(t, ImportStatusFailed, resp.Artifacts[item.DPID].Status, item.Status)
		assert.NotEmpty(t, resp.Artifacts[item.DPID].Error)
	}
	assert.Equal(t, ImportArtifactResult{ID: u.artifact.String(), Status: ImportStatusPending, Origin: gwmodels.OriginGatewayAPI},
		resp.Artifacts[imported.DPID])
	assert.Equal(t, 3, resp.Failed)
	assert.Equal(t, 1, resp.Success)
}

// An itemError's text reaches the gateway as it is, even wrapped; any other error is logged without the item's
// configuration, which may carry credentials.
func TestImportItemErrorTextAndLogging(t *testing.T) {
	u := newImportUnit(t)
	u.provider.applyFn = func(_ *gorm.DB, in importInput) (importOutput, error) {
		if in.Handle == "named" {
			return importOutput{}, fmt.Errorf("while importing: %w", newItemError("LLM provider template %q does not exist", "x"))
		}
		return importOutput{}, errors.New("upstream rejected the request")
	}
	named := importItem(t, kindLLMProvider, "named", ImportStatusDeployed)
	plain := importItem(t, kindLLMProvider, "plain", ImportStatusDeployed)
	plain.Configuration = json.RawMessage(`{"kind":"LlmProvider","metadata":{"name":"plain"},"spec":{"upstream":{"auth":{"value":"sk-very-secret"}}}}`)

	resp, logs := u.push(named, plain)

	assert.Equal(t, failedWith(`LLM provider template "x" does not exist`), resp.Artifacts[named.DPID])
	assert.Equal(t, importFailed, resp.Artifacts[plain.DPID])
	assert.Contains(t, logs, "upstream rejected the request")
	assert.Contains(t, logs, plain.DPID)
	assert.NotContains(t, logs, "sk-very-secret")
	assert.NotContains(t, logs, "LLM provider template", "an item error goes to the gateway, not the log")
}

// A duplicate key means a concurrent push created the same object first, so the item runs once more.
func TestImportRetriesADuplicateKeyOnce(t *testing.T) {
	dup := fmt.Errorf("failed to create: %w", gorm.ErrDuplicatedKey)
	for name, tc := range map[string]struct {
		errs    []error // apply's error on each call; nil once they run out
		applied int
		failed  bool
	}{
		"then succeeds":   {errs: []error{dup}, applied: 2},
		"twice":           {errs: []error{dup, dup}, applied: 2, failed: true},
		"another failure": {errs: []error{errStoreDown}, applied: 1, failed: true},
	} {
		t.Run(name, func(t *testing.T) {
			u := newImportUnit(t)
			apply := u.provider.applyFn
			u.provider.applyFn = func(tx *gorm.DB, in importInput) (importOutput, error) {
				if n := len(u.provider.applied); n <= len(tc.errs) && tc.errs[n-1] != nil {
					return importOutput{}, tc.errs[n-1]
				}
				return apply(tx, in)
			}
			item := importItem(t, kindLLMProvider, "p1", ImportStatusDeployed)

			resp, _ := u.push(item)

			assert.Len(t, u.provider.applied, tc.applied)
			if tc.failed {
				assert.Equal(t, importFailed, resp.Artifacts[item.DPID])
			} else {
				assert.Equal(t, u.artifact.String(), resp.Artifacts[item.DPID].ID)
			}
		})
	}
}

// A pushed document never brings a secretRef into AMP, at any depth, since a pull resolves every one it holds. A
// document with none is passed on as pushed.
func TestImportStripsSecretRefsBeforeImporting(t *testing.T) {
	u := newImportUnit(t)
	withRefs := importItem(t, kindLLMProvider, "p1", ImportStatusDeployed)
	withRefs.Configuration = json.RawMessage(`{"kind":"LlmProvider","metadata":{"name":"p1"},"spec":{` +
		`"limit":12345678901234567890,` +
		`"upstream":{"auth":{"type":"api-key","header":"x-key","secretRef":"llm-providers/victim"}},` +
		`"policies":[{"name":"set-headers","params":{"headers":[{"name":"x","secretRef":"mcp/victim"}]}}]}}`)
	plain := importItem(t, kindLLMProvider, "p2", ImportStatusDeployed)

	resp, _ := u.push(withRefs, plain)

	require.Equal(t, 2, resp.Success)
	require.Len(t, u.provider.applied, 2)
	stripped := string(u.provider.applied[0].Config)
	assert.JSONEq(t, `{"kind":"LlmProvider","metadata":{"name":"p1"},"spec":{"limit":12345678901234567890,`+
		`"upstream":{"auth":{"type":"api-key","header":"x-key"}},`+
		`"policies":[{"name":"set-headers","params":{"headers":[{"name":"x"}]}}]}}`, stripped)
	assert.Contains(t, stripped, "12345678901234567890", "numbers keep their digits")
	assert.Equal(t, plain.Configuration, u.provider.applied[1].Config)
}

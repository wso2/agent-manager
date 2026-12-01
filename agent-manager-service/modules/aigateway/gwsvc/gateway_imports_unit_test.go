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
)

// importLookups is a GatewayImports over mocked repositories, for an organization whose gateway created one
// artifact. Each repository answers until a test makes it fail.
type importLookups struct {
	imports     *GatewayImports
	records     *gwrepomocks.GatewayImportRepositoryMock
	gateways    *gwrepomocks.GatewayRepositoryMock
	deployments *gwrepomocks.DeploymentRepositoryMock
	ouID        string
	gateway     *gwmodels.Gateway
	artifact    uuid.UUID
	rows        []gwmodels.DeploymentStatusRecord // the artifact's status rows
}

func newImportLookups(t *testing.T) *importLookups {
	t.Helper()
	l := &importLookups{ouID: uuid.NewString(), artifact: uuid.New()}
	l.gateway = &gwmodels.Gateway{UUID: uuid.New(), OUID: l.ouID, Name: "edge-1", DisplayName: "Edge gateway"}
	rec := &gwmodels.GatewayImport{
		OrgID: l.ouID, TargetKind: gwmodels.ImportTargetArtifact, TargetID: l.artifact, DeployedArtifactID: &l.artifact,
		GatewayID: l.gateway.UUID,
	}
	l.records = &gwrepomocks.GatewayImportRepositoryMock{
		GetByArtifactFunc: func(_ context.Context, _ string, id uuid.UUID) (*gwmodels.GatewayImport, error) {
			if id != l.artifact {
				return nil, nil //nolint:nilnil // not imported
			}
			copied := *rec
			return &copied, nil
		},
		ListByArtifactsFunc: func(context.Context, string, []uuid.UUID) (map[uuid.UUID]gwmodels.GatewayImport, error) {
			return map[uuid.UUID]gwmodels.GatewayImport{l.artifact: *rec}, nil
		},
		DeleteFunc: func(context.Context, string, uuid.UUID) error { return nil },
	}
	l.records.WithTxFunc = func(*gorm.DB) gwrepo.GatewayImportRepository { return l.records }
	l.gateways = &gwrepomocks.GatewayRepositoryMock{
		GetByUUIDFunc: func(string) (*gwmodels.Gateway, error) { return l.gateway, nil },
	}
	l.deployments = &gwrepomocks.DeploymentRepositoryMock{
		LockStatusRowsFunc: func(context.Context, *gorm.DB, string, []uuid.UUID) error { return nil },
		StatusRecordsForFunc: func(context.Context, string, []uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error) {
			return l.rows, nil
		},
	}
	l.deployments.WithTxFunc = func(*gorm.DB) gwrepo.DeploymentRepository { return l.deployments }
	database, err := gorm.Open(postgres.New(postgres.Config{Conn: &noopTxPool{}}), &gorm.Config{DisableAutomaticPing: true})
	require.NoError(t, err)
	l.imports = NewGatewayImports(database, l.records, l.gateways, l.deployments)
	return l
}

// deployed gives the artifact a status row the gateway runs.
func (l *importLookups) deployed() {
	l.rows = []gwmodels.DeploymentStatusRecord{{
		ArtifactUUID: l.artifact, OUID: l.ouID, GatewayUUID: l.gateway.UUID,
		Status: gwmodels.DeploymentStatusDeployed, StatusDesired: gwmodels.DeploymentStatusDeployed,
	}}
}

// A record that can't be read never passes for "not imported": every check returns the error, so a write that
// would change a gateway's artifact is not let through.
func TestGatewayImportsFailClosedWhenTheRecordCannotBeRead(t *testing.T) {
	l := newImportLookups(t)
	l.records.GetByArtifactFunc = func(context.Context, string, uuid.UUID) (*gwmodels.GatewayImport, error) {
		return nil, errStoreDown
	}
	l.records.ListByArtifactsFunc = func(context.Context, string, []uuid.UUID) (map[uuid.UUID]gwmodels.GatewayImport, error) {
		return nil, errStoreDown
	}
	ctx := context.Background()

	imported, err := l.imports.Imported(ctx, l.ouID, l.artifact)
	assert.ErrorIs(t, err, errStoreDown)
	assert.False(t, imported)
	assert.ErrorIs(t, l.imports.RefuseIfImported(ctx, l.ouID, l.artifact), errStoreDown)
	assert.ErrorIs(t, l.imports.RefuseWhileRunning(ctx, l.ouID, l.artifact, nil), errStoreDown)
	_, err = l.imports.Origins(ctx, l.ouID, []uuid.UUID{l.artifact})
	assert.ErrorIs(t, err, errStoreDown)
	removed := false
	err = l.imports.Forget(ctx, l.ouID, l.artifact, nil, func(*gorm.DB) error { removed = true; return nil })
	assert.ErrorIs(t, err, errStoreDown)
	assert.False(t, removed)
}

// A refusal names the gateway by its display name, else its name, else its id once the organization no longer has
// it. When the gateway can't be read, the refusal still stands, naming the id.
func TestGatewayImportsRefusalNamesTheGateway(t *testing.T) {
	for name, tc := range map[string]struct {
		gateway func(l *importLookups) (*gwmodels.Gateway, error)
		want    func(l *importLookups) string
	}{
		"display name": {
			gateway: func(l *importLookups) (*gwmodels.Gateway, error) { return l.gateway, nil },
			want:    func(*importLookups) string { return "Edge gateway" },
		},
		"name": {
			gateway: func(l *importLookups) (*gwmodels.Gateway, error) {
				gw := *l.gateway
				gw.DisplayName = ""
				return &gw, nil
			},
			want: func(*importLookups) string { return "edge-1" },
		},
		"deleted": {
			gateway: func(*importLookups) (*gwmodels.Gateway, error) { return nil, gorm.ErrRecordNotFound },
			want:    func(l *importLookups) string { return l.gateway.UUID.String() },
		},
		"another organization's": {
			gateway: func(l *importLookups) (*gwmodels.Gateway, error) {
				gw := *l.gateway
				gw.OUID = uuid.NewString()
				return &gw, nil
			},
			want: func(l *importLookups) string { return l.gateway.UUID.String() },
		},
		"unreadable": {
			gateway: func(*importLookups) (*gwmodels.Gateway, error) { return nil, errStoreDown },
			want:    func(l *importLookups) string { return l.gateway.UUID.String() },
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := newImportLookups(t)
			l.gateways.GetByUUIDFunc = func(string) (*gwmodels.Gateway, error) { return tc.gateway(l) }

			err := l.imports.RefuseIfImported(context.Background(), l.ouID, l.artifact)

			require.ErrorIs(t, err, gwerr.ErrManagedByGateway)
			assert.Equal(t, gwerr.ErrManagedByGateway.Error()+" (gateway "+tc.want(l)+")", err.Error())
		})
	}
}

// Origins name each artifact's gateway; when a gateway can't be read the listing fails rather than show a wrong
// origin.
func TestGatewayImportsOriginsFailWhenTheGatewayCannotBeRead(t *testing.T) {
	l := newImportLookups(t)
	l.gateways.GetByUUIDFunc = func(string) (*gwmodels.Gateway, error) { return nil, errStoreDown }
	own := uuid.New()

	_, err := l.imports.Origins(context.Background(), l.ouID, []uuid.UUID{own, l.artifact})

	require.ErrorIs(t, err, errStoreDown)
	assert.Contains(t, err.Error(), "failed to get gateway "+l.gateway.UUID.String())
}

// While the gateway runs an artifact, it is not forgotten: the refusal names the gateway and nothing is removed.
// A status row that can't be read or locked stops the delete too.
func TestGatewayImportsForgetRefusesWhileRunning(t *testing.T) {
	for name, tc := range map[string]struct {
		setup func(l *importLookups)
		want  error
	}{
		"running": {setup: (*importLookups).deployed, want: gwerr.ErrManagedByGateway},
		"rows unreadable": {setup: func(l *importLookups) {
			l.deployments.StatusRecordsForFunc = func(context.Context, string, []uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error) {
				return nil, errStoreDown
			}
		}, want: errStoreDown},
		"rows not locked": {setup: func(l *importLookups) {
			l.deployments.LockStatusRowsFunc = func(context.Context, *gorm.DB, string, []uuid.UUID) error { return errStoreDown }
		}, want: errStoreDown},
	} {
		t.Run(name, func(t *testing.T) {
			l := newImportLookups(t)
			tc.setup(l)
			removed := false

			err := l.imports.Forget(context.Background(), l.ouID, l.artifact, nil, func(*gorm.DB) error {
				removed = true
				return nil
			})

			require.ErrorIs(t, err, tc.want)
			assert.False(t, removed)
			assert.Empty(t, l.records.DeleteCalls())
		})
	}
}

// An artifact no gateway created is forgotten without a record to delete; RefuseWhileRunning lets it through when
// nothing runs it and refuses, unnamed, when a gateway does.
func TestGatewayImportsWithoutARecord(t *testing.T) {
	l := newImportLookups(t)
	own := uuid.New()
	removed := false

	require.NoError(t, l.imports.Forget(context.Background(), l.ouID, own, nil, func(*gorm.DB) error {
		removed = true
		return nil
	}))
	assert.True(t, removed)
	assert.Empty(t, l.records.DeleteCalls())
	require.NoError(t, l.imports.RefuseWhileRunning(context.Background(), l.ouID, own, nil))

	l.rows = []gwmodels.DeploymentStatusRecord{{ArtifactUUID: own, StatusDesired: gwmodels.DeploymentStatusDeployed}}
	err := l.imports.RefuseWhileRunning(context.Background(), l.ouID, own, nil)
	require.ErrorIs(t, err, gwerr.ErrManagedByGateway)
	assert.Equal(t, gwerr.ErrManagedByGateway.Error(), err.Error(), "no gateway is named")
}

// A nil GatewayImports treats everything as AMP's own.
func TestNilGatewayImportsRefusesNothing(t *testing.T) {
	var g *GatewayImports
	ctx, id := context.Background(), uuid.New()

	imported, err := g.Imported(ctx, "org", id)
	require.NoError(t, err)
	assert.False(t, imported)
	require.NoError(t, g.RefuseIfImported(ctx, "org", id))
	require.NoError(t, g.RefuseWhileRunning(ctx, "org", id, nil))
	origins, err := g.Origins(ctx, "org", []uuid.UUID{id})
	require.NoError(t, err)
	assert.Equal(t, gwmodels.OriginControlPlane, origins[id].Origin)
}

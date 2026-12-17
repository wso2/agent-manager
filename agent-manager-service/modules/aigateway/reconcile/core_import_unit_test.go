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

package reconcile

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/eventhub"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
)

// importCore is a core over a repository that reports every artifact as imported, or as AMP's own when imported is
// false, and counts the writes and events that reach it.
type importCore struct {
	core                                  *Core
	repo                                  *gwrepomocks.DeploymentRepositoryMock
	imports                               *gwrepomocks.GatewayImportRepositoryMock
	published                             int
	starts, pendings, undeploys, restores int
}

type countingHub struct {
	eventhub.EventHub
	published *int
}

func (h countingHub) PublishEventTx(context.Context, *gorm.DB, string, eventhub.Event) error {
	*h.published++
	return nil
}

func newImportCore(imported bool) *importCore {
	c := &importCore{}
	c.repo = &gwrepomocks.DeploymentRepositoryMock{
		StartDeployFunc: func(_ context.Context, _ *gorm.DB, _ gwmodels.Placement, d *gwmodels.Deployment) error {
			c.starts++
			now := time.Now()
			d.DeploymentID, d.UpdatedAt = uuid.New(), &now
			return nil
		},
		InsertPendingFunc: func(context.Context, *gorm.DB, gwmodels.Placement, string) (bool, error) {
			c.pendings++
			return true, nil
		},
		BeginUndeployFunc: func(context.Context, *gorm.DB, gwmodels.Placement) (bool, error) {
			c.undeploys++
			return true, nil
		},
		StartRestoreFunc: func(context.Context, *gorm.DB, gwmodels.Placement, uuid.UUID) error {
			c.restores++
			return nil
		},
		GetWithStateCtxFunc: func(context.Context, string, string, string) (*gwmodels.Deployment, error) {
			return &gwmodels.Deployment{Name: "d"}, nil
		},
		GetStatusRecordFunc: func(context.Context, gwmodels.Placement) (*gwmodels.DeploymentStatusRecord, error) {
			return &gwmodels.DeploymentStatusRecord{}, nil
		},
	}
	c.repo.WithTxFunc = func(*gorm.DB) gwrepo.DeploymentRepository { return c.repo }
	c.imports = &gwrepomocks.GatewayImportRepositoryMock{
		MarkFunc: func(context.Context, *gorm.DB, string, uuid.UUID) (*gwmodels.ImportedArtifact, error) {
			if imported {
				return &gwmodels.ImportedArtifact{}, nil
			}
			return nil, nil //nolint:nilnil // an unmarked artifact has no mark
		},
	}
	c.core = NewCore(nil, c.repo, countingHub{published: &c.published}, Kinds{stubKind{}}, Config{}, discardLogger()).
		WithImports(c.imports)
	return c
}

func importPlacement() gwmodels.Placement {
	return gwmodels.Placement{
		ArtifactRef: gwmodels.ArtifactRef{OUID: "ou", ArtifactUUID: uuid.New(), Kind: gwmodels.KindMCPProxy},
		GatewayUUID: uuid.New(),
	}
}

func TestReconcileRefusesImportedPlacementChange(t *testing.T) {
	t.Run("deploy", func(t *testing.T) { refusesImportedDeploy(t) })
	t.Run("undeploy", func(t *testing.T) { refusesImportedUndeploy(t) })
	t.Run("restore", func(t *testing.T) { refusesImportedRestore(t) })
}

func refusesImportedDeploy(t *testing.T) {
	c := newImportCore(true)

	_, err := c.core.Deploy(context.Background(), &gorm.DB{}, importPlacement())

	require.ErrorIs(t, err, gwerr.ErrArtifactReadOnly)
	assert.Zero(t, c.starts)
	assert.Zero(t, c.pendings)
	assert.Zero(t, c.published)

	own := newImportCore(false)
	_, err = own.core.Deploy(context.Background(), &gorm.DB{}, importPlacement())
	require.NoError(t, err)
	assert.Equal(t, 1, own.starts, "an AMP artifact reaches StartDeploy")
	assert.Equal(t, 1, own.published)
}

func TestDeployRefusesImportOwedToTheWorker(t *testing.T) {
	c := newImportCore(true)
	c.core = NewCore(nil, c.repo, countingHub{published: &c.published}, Kinds{deferredKind{}}, Config{}, discardLogger()).
		WithImports(c.imports)

	_, err := c.core.Deploy(context.Background(), &gorm.DB{}, importPlacement())

	require.ErrorIs(t, err, gwerr.ErrArtifactReadOnly)
	assert.Zero(t, c.pendings, "no PENDING row is owed on an import")

	own := newImportCore(false)
	own.core = NewCore(nil, own.repo, countingHub{published: &own.published}, Kinds{deferredKind{}}, Config{}, discardLogger()).
		WithImports(own.imports)
	applied, err := own.core.Deploy(context.Background(), &gorm.DB{}, importPlacement())
	require.NoError(t, err)
	assert.Equal(t, 1, own.pendings, "an AMP artifact is owed a render")
	assert.True(t, applied.Nudge)
}

// deferredKind leaves its render to the worker.
type deferredKind struct{ stubKind }

func (deferredKind) RendersInline() bool { return false }

func refusesImportedUndeploy(t *testing.T) {
	c := newImportCore(true)

	err := c.core.Undeploy(context.Background(), &gorm.DB{}, importPlacement())

	require.ErrorIs(t, err, gwerr.ErrArtifactReadOnly)
	assert.Zero(t, c.undeploys)
	assert.Zero(t, c.published)

	own := newImportCore(false)
	require.NoError(t, own.core.Undeploy(context.Background(), &gorm.DB{}, importPlacement()))
	assert.Equal(t, 1, own.undeploys, "an AMP artifact reaches BeginUndeploy")
	assert.Equal(t, 1, own.published)
}

func refusesImportedRestore(t *testing.T) {
	c := newImportCore(true)

	err := c.core.Restore(context.Background(), &gorm.DB{}, importPlacement(), uuid.New())

	require.ErrorIs(t, err, gwerr.ErrArtifactReadOnly)
	assert.Zero(t, c.restores)
	assert.Zero(t, c.published)

	own := newImportCore(false)
	require.NoError(t, own.core.Restore(context.Background(), &gorm.DB{}, importPlacement(), uuid.New()))
	assert.Equal(t, 1, own.restores, "an AMP artifact reaches StartRestore")
	assert.Equal(t, 1, own.published)
}

func TestImportCheckFailureIsReturned(t *testing.T) {
	c := newImportCore(false)
	c.imports.MarkFunc = func(context.Context, *gorm.DB, string, uuid.UUID) (*gwmodels.ImportedArtifact, error) {
		return nil, assert.AnError
	}
	ctx, tx, p := context.Background(), &gorm.DB{}, importPlacement()

	_, err := c.core.Deploy(ctx, tx, p)
	assert.ErrorIs(t, err, assert.AnError)
	assert.ErrorIs(t, c.core.Undeploy(ctx, tx, p), assert.AnError)
	assert.ErrorIs(t, c.core.Restore(ctx, tx, p, uuid.New()), assert.AnError)
	assert.Zero(t, c.starts+c.undeploys+c.restores+c.published, "nothing is written when the check fails")
}

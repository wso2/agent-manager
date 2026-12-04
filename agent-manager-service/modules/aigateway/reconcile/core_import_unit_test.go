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
	core                                                       *Core
	repo                                                       *gwrepomocks.DeploymentRepositoryMock
	published                                                  int
	starts, pendings, undeploys, restores, deleteEventGateways int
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
		IsImportedFunc: func(context.Context, *gorm.DB, string, uuid.UUID) (bool, error) { return imported, nil },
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
		DeleteEventGatewaysFunc: func(context.Context, string, uuid.UUID) ([]string, error) {
			c.deleteEventGateways++
			return []string{uuid.NewString(), uuid.NewString()}, nil
		},
	}
	c.repo.WithTxFunc = func(*gorm.DB) gwrepo.DeploymentRepository { return c.repo }
	c.core = NewCore(nil, c.repo, countingHub{published: &c.published}, Kinds{stubKind{}}, Config{}, discardLogger())
	return c
}

func importPlacement() gwmodels.Placement {
	return gwmodels.Placement{
		ArtifactRef: gwmodels.ArtifactRef{OUID: "ou", ArtifactUUID: uuid.New(), Kind: gwmodels.KindMCPProxy},
		GatewayUUID: uuid.New(),
	}
}

func TestDeployRefusesImport(t *testing.T) {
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
	c.core = NewCore(nil, c.repo, countingHub{published: &c.published}, Kinds{deferredKind{}}, Config{}, discardLogger())

	_, err := c.core.Deploy(context.Background(), &gorm.DB{}, importPlacement())

	require.ErrorIs(t, err, gwerr.ErrArtifactReadOnly)
	assert.Zero(t, c.pendings, "no PENDING row is owed on an import")

	own := newImportCore(false)
	own.core = NewCore(nil, own.repo, countingHub{published: &own.published}, Kinds{deferredKind{}}, Config{}, discardLogger())
	applied, err := own.core.Deploy(context.Background(), &gorm.DB{}, importPlacement())
	require.NoError(t, err)
	assert.Equal(t, 1, own.pendings, "an AMP artifact is owed a render")
	assert.True(t, applied.Nudge)
}

// deferredKind leaves its render to the worker.
type deferredKind struct{ stubKind }

func (deferredKind) RendersInline() bool { return false }

func TestUndeployRefusesImport(t *testing.T) {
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

func TestRestoreRefusesImport(t *testing.T) {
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

func TestPrepareDeleteOfImportHasNoEvents(t *testing.T) {
	c := newImportCore(true)
	ref := importPlacement().ArtifactRef

	events, err := c.core.PrepareDelete(context.Background(), &gorm.DB{}, ref)
	require.NoError(t, err)
	require.NoError(t, events.Publish(context.Background(), &gorm.DB{}))

	assert.Zero(t, c.deleteEventGateways, "an import's delete fans out to no gateway")
	assert.Zero(t, c.published)

	own := newImportCore(false)
	events, err = own.core.PrepareDelete(context.Background(), &gorm.DB{}, ref)
	require.NoError(t, err)
	require.NoError(t, events.Publish(context.Background(), &gorm.DB{}))
	assert.Equal(t, 1, own.deleteEventGateways)
	assert.Equal(t, 2, own.published, "an AMP artifact's delete event reaches every gateway the repository names")
}

func TestImportCheckFailureIsReturned(t *testing.T) {
	c := newImportCore(false)
	c.repo.IsImportedFunc = func(context.Context, *gorm.DB, string, uuid.UUID) (bool, error) {
		return false, assert.AnError
	}
	ctx, tx, p := context.Background(), &gorm.DB{}, importPlacement()

	_, err := c.core.Deploy(ctx, tx, p)
	assert.ErrorIs(t, err, assert.AnError)
	assert.ErrorIs(t, c.core.Undeploy(ctx, tx, p), assert.AnError)
	assert.ErrorIs(t, c.core.Restore(ctx, tx, p, uuid.New()), assert.AnError)
	_, err = c.core.PrepareDelete(ctx, tx, p.ArtifactRef)
	assert.ErrorIs(t, err, assert.AnError)
	assert.Zero(t, c.starts+c.undeploys+c.restores+c.deleteEventGateways+c.published, "nothing is written when the check fails")
}

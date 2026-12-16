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
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo/gwrepomocks"
)

type countingLister struct {
	rows  []modkit.ManagedRow
	calls int
}

func (l *countingLister) List(context.Context, string) ([]modkit.ManagedRow, error) {
	l.calls++
	return l.rows, nil
}

// A list resolves the marks of all its rows with one mark query and one core listing, however many rows there are.
func TestImportedOfLooksUpOncePerList(t *testing.T) {
	kind := gwmodels.CoreKindMCPServer
	live, gone := "core-live", "core-gone"
	ids := []uuid.UUID{uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()}
	marks := map[uuid.UUID]gwmodels.ImportedArtifact{
		ids[0]: {ArtifactUUID: ids[0], CoreKind: &kind, CoreID: &live, SourceLabel: "gw"},
		ids[1]: {ArtifactUUID: ids[1], CoreKind: &kind, CoreID: &live, SourceLabel: "gw"},
		ids[2]: {ArtifactUUID: ids[2], CoreKind: &kind, CoreID: &gone, SourceLabel: "gw"},
		ids[3]: {ArtifactUUID: ids[3], SourceLabel: "gw"},
	}
	imports := &gwrepomocks.GatewayImportRepositoryMock{
		MarksOfFunc: func(context.Context, string, []uuid.UUID) (map[uuid.UUID]gwmodels.ImportedArtifact, error) {
			return marks, nil
		},
	}
	lister := &countingLister{rows: []modkit.ManagedRow{{ID: live}}}
	guard := NewImportGuard(nil, imports, nil, lister)

	got, err := guard.ImportedOf(context.Background(), "org", ids)

	require.NoError(t, err)
	assert.Len(t, imports.MarksOfCalls(), 1, "one mark lookup for the whole list")
	assert.Equal(t, 1, lister.calls, "one core listing for the whole list")
	assert.Len(t, got, 3, "the detached row and the unmarked one are left out")
	assert.Contains(t, got, ids[0])
	assert.Contains(t, got, ids[3])
	assert.NotContains(t, got, ids[2])
	assert.NotContains(t, got, ids[4])
}

func TestImportedOfNeedsNoLookupForNoRows(t *testing.T) {
	imports := &gwrepomocks.GatewayImportRepositoryMock{}
	guard := NewImportGuard(nil, imports, nil, &countingLister{})

	got, err := guard.ImportedOf(context.Background(), "org", nil)

	require.NoError(t, err)
	assert.Empty(t, got)
	assert.Empty(t, imports.MarksOfCalls())
}

func TestImportedOfReportsMarkLookupFailure(t *testing.T) {
	imports := &gwrepomocks.GatewayImportRepositoryMock{
		MarksOfFunc: func(context.Context, string, []uuid.UUID) (map[uuid.UUID]gwmodels.ImportedArtifact, error) {
			return nil, errors.New("db down")
		},
	}
	guard := NewImportGuard(nil, imports, nil, &countingLister{})

	_, err := guard.ImportedOf(context.Background(), "org", []uuid.UUID{uuid.New()})

	require.ErrorContains(t, err, "failed to read the import marks")
}

func TestRequireImportUndeployedReportsStatusFailure(t *testing.T) {
	deployments := &gwrepomocks.DeploymentRepositoryMock{
		StatusRecordsForFunc: func(context.Context, string, []uuid.UUID) ([]gwmodels.DeploymentStatusRecord, error) {
			return nil, errors.New("db down")
		},
	}

	err := requireImportUndeployed(context.Background(), deployments, "org", uuid.New())

	require.ErrorContains(t, err, "failed to read the deployment status")
}

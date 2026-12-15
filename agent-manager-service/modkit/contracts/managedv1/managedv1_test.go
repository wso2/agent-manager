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

package managedv1_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/managedv1"
)

// fakeUnit records what the typed helpers pass through.
type fakeUnit struct {
	applyKind, releaseKind, handle string
	spec                           any
	revision                       int64
	label                          string
}

func (u *fakeUnit) Tx() *gorm.DB { return nil }

func (u *fakeUnit) Apply(kind string, spec any, revision int64, label string) (modkit.ApplyResult, error) {
	u.applyKind, u.spec, u.revision, u.label = kind, spec, revision, label
	return modkit.ApplyResult{ID: "id-1", Outcome: modkit.OutcomeCreated}, nil
}

func (u *fakeUnit) Release(kind, handle string) error {
	u.releaseKind, u.handle = kind, handle
	return nil
}

type fakeManaged struct {
	unit *fakeUnit
	kind string
}

func (m *fakeManaged) Do(ctx context.Context, fn func(context.Context, modkit.ManagedTx) error) error {
	return fn(ctx, m.unit)
}

func (m *fakeManaged) List(_ context.Context, kind string) ([]modkit.ManagedRow, error) {
	m.kind = kind
	return []modkit.ManagedRow{{Handle: "h", ID: "id-1", Revision: 3}}, nil
}

// fakeCore and fakeRuntime answer only what the helpers use.
type fakeCore struct {
	modkit.CoreAPI
	managed *fakeManaged
}

func (c fakeCore) Managed() modkit.ManagedResources { return c.managed }

type fakeRuntime struct {
	modkit.Runtime
	core fakeCore
}

func (r fakeRuntime) Core() modkit.CoreAPI { return r.core }

// The typed helpers pass the kind's id, the spec, the revision and the label through unchanged.
func TestHelpersPassThrough(t *testing.T) {
	m := &fakeManaged{unit: &fakeUnit{}}
	rt := fakeRuntime{core: fakeCore{managed: m}}
	spec := managedv1.Server{Handle: "srv", Upstream: managedv1.Endpoint{URL: "https://mcp.example.com"}}

	err := managedv1.Do(context.Background(), rt, func(_ context.Context, u modkit.ManagedTx) error {
		res, err := managedv1.Apply(u, managedv1.MCPServer, managedv1.Item[managedv1.Server]{Spec: spec, Revision: 7, SourceLabel: "prod-eu"})
		require.NoError(t, err)
		assert.Equal(t, modkit.ApplyResult{ID: "id-1", Outcome: modkit.OutcomeCreated}, res)
		return managedv1.Release(u, managedv1.LLMProvider, "p")
	})
	require.NoError(t, err)
	assert.Equal(t, spec, m.unit.spec)
	assert.EqualValues(t, 7, m.unit.revision)
	assert.Equal(t, "prod-eu", m.unit.label)
	assert.Equal(t, "mcp_server/v1", m.unit.applyKind, "the apply's kind")
	assert.Equal(t, "llm_provider/v1", m.unit.releaseKind, "the release's kind")
	assert.Equal(t, "p", m.unit.handle)

	rows, err := managedv1.List(context.Background(), rt, managedv1.LLMProviderTemplate)
	require.NoError(t, err)
	assert.Equal(t, "llm_provider_template/v1", m.kind)
	assert.Equal(t, []modkit.ManagedRow{{Handle: "h", ID: "id-1", Revision: 3}}, rows)
}

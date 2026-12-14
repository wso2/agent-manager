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

package gwtest

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/managedv1"
)

func applyOnce(t *testing.T, f *FakeManaged, spec any, revision int64) (modkit.ApplyResult, error) {
	t.Helper()
	var res modkit.ApplyResult
	err := f.Do(context.Background(), func(_ context.Context, u modkit.ManagedTx) error {
		var err error
		res, err = u.Apply(string(managedv1.LLMProvider), spec, revision, "gw")
		return err
	})
	return res, err
}

func TestFakeManagedApplyOutcomes(t *testing.T) {
	f := &FakeManaged{}
	spec := managedv1.Provider{Handle: "p1"}

	created, err := applyOnce(t, f, spec, 10)
	require.NoError(t, err)
	assert.Equal(t, modkit.OutcomeCreated, created.Outcome)
	assert.NotEmpty(t, created.ID)

	stale, err := applyOnce(t, f, spec, 10)
	require.NoError(t, err)
	assert.Equal(t, modkit.OutcomeStale, stale.Outcome)
	assert.Equal(t, created.ID, stale.ID)

	updated, err := applyOnce(t, f, spec, 11)
	require.NoError(t, err)
	assert.Equal(t, modkit.OutcomeUpdated, updated.Outcome)

	rows, err := f.List(context.Background(), string(managedv1.LLMProvider))
	require.NoError(t, err)
	assert.Equal(t, []modkit.ManagedRow{{Handle: "p1", ID: created.ID, Revision: 11}}, rows)
	assert.Equal(t, 3, f.DoCalls)
	assert.Equal(t, 1, f.ListCalls)
	assert.Len(t, f.Applied, 3)
}

func TestFakeManagedClash(t *testing.T) {
	clash := &modkit.ClashError{ID: "c1", Owner: "user"}
	f := &FakeManaged{Clash: map[string]*modkit.ClashError{"llm_provider/p1": clash}}

	_, err := applyOnce(t, f, managedv1.Provider{Handle: "p1"}, 1)

	var got *modkit.ClashError
	require.ErrorAs(t, err, &got)
	assert.Same(t, clash, got)
	assert.ErrorIs(t, err, modkit.ErrManagedClash)
	assert.Empty(t, f.Applied)
}

func TestFakeManagedSpecsAndRelease(t *testing.T) {
	f := &FakeManaged{}
	err := f.Do(context.Background(), func(_ context.Context, u modkit.ManagedTx) error {
		_, err := u.Apply(string(managedv1.LLMProviderTemplate), managedv1.Template{Handle: "t"}, 1, "gw")
		require.NoError(t, err)
		_, err = u.Apply(string(managedv1.MCPServer), managedv1.Server{Handle: "s"}, 1, "gw")
		require.NoError(t, err)
		_, err = u.Apply(string(managedv1.MCPServer), 42, 1, "gw")
		assert.Error(t, err)
		return u.Release(string(managedv1.MCPServer), "s")
	})
	require.NoError(t, err)

	rows, _ := f.List(context.Background(), string(managedv1.MCPServer))
	assert.Empty(t, rows)
	assert.Equal(t, []string{"mcp_server/v1/s"}, f.Released)

	// A released row is a user's now: Apply clashes, and a second Release of it is refused too.
	err = f.Do(context.Background(), func(_ context.Context, u modkit.ManagedTx) error {
		_, err := u.Apply(string(managedv1.MCPServer), managedv1.Server{Handle: "s"}, 2, "gw")
		var clash *modkit.ClashError
		require.ErrorAs(t, err, &clash)
		assert.Equal(t, "user", clash.Owner)
		assert.Error(t, u.Release(string(managedv1.MCPServer), "s"))
		return nil
	})
	require.NoError(t, err)
}

func TestFakeManagedReleaseUnknownHandle(t *testing.T) {
	err := (&FakeManaged{}).Do(context.Background(), func(_ context.Context, u modkit.ManagedTx) error {
		return u.Release(string(managedv1.MCPServer), "nope")
	})

	assert.ErrorIs(t, err, modkit.ErrNotFound)
}

func TestFakeManagedRollsBackAFailedUnit(t *testing.T) {
	f := &FakeManaged{}
	_, err := applyOnce(t, f, managedv1.Provider{Handle: "keep"}, 1)
	require.NoError(t, err)
	_, err = applyOnce(t, f, managedv1.Provider{Handle: "gone"}, 1)
	require.NoError(t, err)
	boom := errors.New("boom")

	err = f.Do(context.Background(), func(_ context.Context, u modkit.ManagedTx) error {
		_, err := u.Apply(string(managedv1.LLMProvider), managedv1.Provider{Handle: "new"}, 1, "gw")
		require.NoError(t, err)
		_, err = u.Apply(string(managedv1.LLMProvider), managedv1.Provider{Handle: "keep"}, 2, "gw")
		require.NoError(t, err)
		require.NoError(t, u.Release(string(managedv1.LLMProvider), "gone"))
		return boom
	})

	require.ErrorIs(t, err, boom)
	rows, err := f.List(context.Background(), string(managedv1.LLMProvider))
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"keep", "gone"}, []string{rows[0].Handle, rows[1].Handle})
	for _, r := range rows {
		assert.EqualValues(t, 1, r.Revision)
	}
	assert.Len(t, f.Applied, 2)
	assert.Empty(t, f.Released)
	// The released handle is not user-owned after the rollback.
	_, err = applyOnce(t, f, managedv1.Provider{Handle: "gone"}, 2)
	assert.NoError(t, err)
}

func TestFakeManagedDoPropagatesError(t *testing.T) {
	boom := errors.New("boom")

	err := (&FakeManaged{}).Do(context.Background(), func(context.Context, modkit.ManagedTx) error { return boom })

	assert.ErrorIs(t, err, boom)
}

func TestCoreManagedDefaultsToUnimplemented(t *testing.T) {
	assert.IsType(t, modkit.UnimplementedManaged{}, (&Core{}).Managed())
	f := &FakeManaged{}
	assert.Same(t, f, (&Core{ManagedResources: f}).Managed())
}

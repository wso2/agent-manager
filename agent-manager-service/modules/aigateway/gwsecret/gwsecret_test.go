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

// Package gwsecret keeps the gateway's credentials in the module's secret
package gwsecret_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

func TestSealStoresTheValueAndLeavesItsPath(t *testing.T) {
	ctx, secrets := context.Background(), gwtest.NewSecrets()
	path := gwsecret.LLMProxy(uuid.New())
	value := "sk-upstream"
	auth := &gwmodels.UpstreamAuth{Value: &value}

	require.NoError(t, gwsecret.Seal(ctx, secrets, "org-1", path, auth))

	assert.Nil(t, auth.Value, "the row never holds the value")
	require.NotNil(t, auth.SecretRef)
	assert.Equal(t, path, *auth.SecretRef)
	got, err := secrets.Get(ctx, "org-1", path)
	require.NoError(t, err)
	assert.Equal(t, value, got)

	require.NoError(t, gwsecret.Seal(ctx, secrets, "org-1", path, auth), "a kept reference is left alone")
	assert.Equal(t, 1, secrets.Len())
}

func TestSealDeletesTheValueOfARowWithoutCredential(t *testing.T) {
	ctx, secrets := context.Background(), gwtest.NewSecrets()
	path := gwsecret.LLMProxy(uuid.New())
	require.NoError(t, secrets.Put(ctx, "org-1", path, "old"))

	require.NoError(t, gwsecret.Seal(ctx, secrets, "org-1", path, &gwmodels.UpstreamAuth{}))

	assert.Zero(t, secrets.Len())
}

func TestSealRefusesAnotherResourcesReference(t *testing.T) {
	other := gwsecret.LLMProxy(uuid.New())
	err := gwsecret.Seal(context.Background(), gwtest.NewSecrets(), "org-1", gwsecret.LLMProxy(uuid.New()),
		&gwmodels.UpstreamAuth{SecretRef: &other})
	assert.ErrorContains(t, err, "does not belong to this resource")
}

func TestStoreRefusesUntilActivated(t *testing.T) {
	st := gwsecret.NewStore()
	_, err := st.In(nil).Get(context.Background(), "org-1", "a")
	require.Error(t, err)

	st.Use(gwtest.NewSecrets())
	require.NoError(t, st.In(nil).Put(context.Background(), "org-1", "a", "v"))
	got, err := st.Get(context.Background(), "org-1", "a")
	require.NoError(t, err)
	assert.Equal(t, "v", got)
}

// stagingSecrets records what Prepare was asked to stage and refuses empty values, as an external vault does.
type stagingSecrets struct {
	*gwtest.Secrets
	staged []string
}

func (s *stagingSecrets) Prepare(ctx context.Context, _, path, value string) (context.Context, error) {
	if value == "" {
		return ctx, errors.New("secret value cannot be empty")
	}
	s.staged = append(s.staged, path)
	return ctx, nil
}

// An empty value is treated as no credential before sealing, so staging must not reject it first.
func TestPrepareStagesNothingForAnEmptyValue(t *testing.T) {
	secrets := &stagingSecrets{Secrets: gwtest.NewSecrets()}
	empty, value := "", "sk-upstream"
	for _, auth := range []*gwmodels.UpstreamAuth{nil, {}, {Value: &empty}} {
		_, err := gwsecret.Prepare(context.Background(), secrets, "org-1", "p", auth)
		require.NoError(t, err)
	}
	assert.Empty(t, secrets.staged)

	_, err := gwsecret.Prepare(context.Background(), secrets, "org-1", "p", &gwmodels.UpstreamAuth{Value: &value})
	require.NoError(t, err)
	assert.Equal(t, []string{"p"}, secrets.staged)
}

func TestTransactionStorePreparesThroughTheActiveStore(t *testing.T) {
	st := gwsecret.NewStore()
	secrets := &stagingSecrets{Secrets: gwtest.NewSecrets()}
	st.Use(secrets)
	_, err := st.In(nil).Prepare(context.Background(), "org-1", "p", "v")
	require.NoError(t, err)
	assert.Equal(t, []string{"p"}, secrets.staged)
}

// The store reports the active store's versions, directly and through a transaction, and refuses before activation.
func TestStoreReportsVersionsOfTheActiveStore(t *testing.T) {
	ctx := context.Background()
	st := gwsecret.NewStore()
	_, err := st.Version(ctx, "org", "p")
	require.Error(t, err, "nothing is behind the store before activation")

	secrets := gwtest.NewSecrets()
	st.Use(secrets)
	_, err = st.Version(ctx, "org", "p")
	require.ErrorIs(t, err, modkit.ErrNotFound)
	require.NoError(t, st.Put(ctx, "org", "p", "one"))
	first, err := st.Version(ctx, "org", "p")
	require.NoError(t, err)
	require.NoError(t, st.Put(ctx, "org", "p", "two"))
	second, err := st.In(nil).(modkit.SecretVersioner).Version(ctx, "org", "p")
	require.NoError(t, err)
	assert.NotEqual(t, first, second)

	st.Use(versionless{secrets})
	_, err = st.Version(ctx, "org", "p")
	require.ErrorIs(t, err, modkit.ErrNotImplemented, "a store that keeps no versions says so")
}

func TestStoreRunsTheTransactionOfTheStoreBehindIt(t *testing.T) {
	ctx := context.Background()
	fn := func(context.Context, *gorm.DB) error { return errors.New("ran") }

	require.ErrorContains(t, modkit.WithSecretTransaction(ctx, nil, gwsecret.NewStore(), fn), "not available")

	st := gwsecret.NewStore()
	host := &stagingHost{Secrets: gwtest.NewSecrets()}
	st.Use(host)
	require.EqualError(t, modkit.WithSecretTransaction(ctx, nil, st, fn), "ran")
	assert.Equal(t, 1, host.calls)
}

// stagingHost is a store with the host's staging transaction, which here only counts its calls.
type stagingHost struct {
	*gwtest.Secrets
	calls int
}

func (h *stagingHost) WithCredentialTransaction(
	ctx context.Context, tx *gorm.DB, fn func(context.Context, *gorm.DB) error,
) error {
	h.calls++
	return fn(ctx, tx)
}

// versionless hides the Version method of the store it wraps.
type versionless struct{ s *gwtest.Secrets }

func (v versionless) Prepare(ctx context.Context, orgID, path, value string) (context.Context, error) {
	return v.s.Prepare(ctx, orgID, path, value)
}

func (v versionless) Put(ctx context.Context, orgID, path, value string) error {
	return v.s.Put(ctx, orgID, path, value)
}

func (v versionless) Get(ctx context.Context, orgID, path string) (string, error) {
	return v.s.Get(ctx, orgID, path)
}

func (v versionless) Delete(ctx context.Context, orgID, path string) error {
	return v.s.Delete(ctx, orgID, path)
}

func (v versionless) In(*gorm.DB) modkit.Secrets { return v }

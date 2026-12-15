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

package gwrepo

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
)

func emptyAuth() *gwmodels.UpstreamAuth {
	authType, header, empty := "api-key", "Authorization", ""
	return &gwmodels.UpstreamAuth{Type: &authType, Header: &header, Value: &empty}
}

func valueAuth(v string) *gwmodels.UpstreamAuth {
	authType, header := "api-key", "Authorization"
	return &gwmodels.UpstreamAuth{Type: &authType, Header: &header, Value: &v}
}

func requireNoCredential(t *testing.T, auth *gwmodels.UpstreamAuth) {
	t.Helper()
	require.NotNil(t, auth)
	require.NotNil(t, auth.Type)
	require.Equal(t, "none", *auth.Type)
	require.Nil(t, auth.Header)
	require.Nil(t, auth.Value, "the empty value is not serialized")
	require.Nil(t, auth.SecretRef, "no reference is left dangling")
}

// An explicitly empty upstream value clears the proxy credential without staging a new value.
func TestLLMProxyRepo_EmptyUpstreamAuth(t *testing.T) {
	gdb := db.GetDB()
	secrets := gwtest.NewStagingSecrets()
	repo := NewLLMProxyRepo(gdb, secrets)
	org := newOrg(t)
	_, seeded := seedLLMProxy(t, org)
	var base gwmodels.LLMProxy
	require.NoError(t, gdb.Where("id = ?", seeded).Take(&base).Error)

	handle := "empty-auth-proxy"
	p := &gwmodels.LLMProxy{
		ProjectUUID: base.ProjectUUID, ProviderUUID: base.ProviderUUID,
		Configuration: gwmodels.LLMProxyConfig{Name: "p", Version: "v1", UpstreamAuth: emptyAuth()},
	}
	require.NoError(t, repo.Create(context.Background(), p, handle, "p", "v1", org))
	var stored gwmodels.LLMProxy
	require.NoError(t, gdb.Where("id = ?", p.UUID).Take(&stored).Error)
	requireNoCredential(t, stored.Configuration.UpstreamAuth)
	require.Zero(t, secrets.Len())

	update := func(auth *gwmodels.UpstreamAuth) {
		require.NoError(t, repo.Update(t.Context(), &gwmodels.LLMProxy{
			ProjectUUID: base.ProjectUUID, ProviderUUID: base.ProviderUUID,
			Configuration: gwmodels.LLMProxyConfig{Name: "p", Version: "v1", UpstreamAuth: auth},
		}, handle, org))
	}
	update(valueAuth("sk-1"))
	require.Equal(t, 1, secrets.Len())

	update(emptyAuth())
	require.NoError(t, gdb.Where("id = ?", p.UUID).Take(&stored).Error)
	requireNoCredential(t, stored.Configuration.UpstreamAuth)
	require.Zero(t, secrets.Len(), "the explicit clear deletes the old credential")
}

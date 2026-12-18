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
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwerr"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwrepo"
)

// An endpoint key an agent's model configuration holds is changed only through that configuration: the endpoint's
// own key routes refuse to replace, rotate or revoke it, and its listing names the configuration.
func TestModelEndpointAgentKeysAreTheConfigurations(t *testing.T) {
	f := newModelDeployFixture(t)
	ctx := auditableCtx(t)
	org := f.sync.ouID
	e := f.newEndpoint(t)
	gormDB := db.GetDB()
	svc := NewModelEndpointAPIKeyService(f.repo, gwrepo.NewGatewayRepo(gormDB), NewGatewayEventsService(f.hub), gwrepo.NewAPIKeyRepo(gormDB))
	ref := e.UUID.String()

	// The configuration's key, issued through the agent-side calls.
	agentKey, err := svc.CreateAPIKey(ctx, org, ref, &gwmodels.CreateAPIKeyRequest{
		Name: "agent-chat", DisplayName: "agent-chat", Purpose: gwmodels.APIKeyPurposeConsoleManaged,
	})
	require.NoError(t, err)
	require.NotEmpty(t, agentKey.APIKey)
	rotated, err := svc.RotateAPIKey(ctx, org, e.Handle(), "agent-chat", &gwmodels.RotateAPIKeyRequest{})
	require.NoError(t, err)
	assert.NotEqual(t, agentKey.APIKey, rotated.APIKey)

	// A user's key, named from its display name.
	userKey, err := svc.CreateUserAPIKey(ctx, org, ref, &gwmodels.CreateAPIKeyRequest{DisplayName: "CI Runner"})
	require.NoError(t, err)
	require.NotEmpty(t, userKey.APIKey)

	// The endpoint's own routes refuse the configuration's key.
	_, err = svc.CreateUserAPIKey(ctx, org, ref, &gwmodels.CreateAPIKeyRequest{Name: "agent-chat"})
	require.ErrorIs(t, err, gwerr.ErrModelKeyAgentManaged)
	_, err = svc.RotateUserAPIKey(ctx, org, ref, "agent-chat", &gwmodels.RotateAPIKeyRequest{})
	require.ErrorIs(t, err, gwerr.ErrModelKeyAgentManaged)
	require.ErrorIs(t, svc.RevokeUserAPIKey(ctx, org, ref, "agent-chat"), gwerr.ErrModelKeyAgentManaged)

	// The listing names the configuration that owns the agent key, and no owner for the user's.
	svc.SetBindingLookup(func(context.Context, string) ([]ModelBindingUse, error) {
		return []ModelBindingUse{
			{Endpoint: e.Handle(), KeyName: "agent-chat", AgentID: "support-bot", Project: "default", Config: "chat"},
			{Endpoint: "elsewhere", KeyName: "other", AgentID: "x", Project: "p", Config: "c"},
		}, nil
	})
	list, err := svc.ListAPIKeys(context.Background(), org, ref)
	require.NoError(t, err)
	owners := map[string]*gwmodels.APIKeyManagedBy{}
	for _, k := range list.Keys {
		owners[k.Name] = k.ManagedBy
	}
	require.Contains(t, owners, "agent-chat")
	require.NotNil(t, owners["agent-chat"])
	assert.Equal(t, "support-bot", owners["agent-chat"].AgentName)
	assert.Equal(t, "chat", owners["agent-chat"].ConfigurationName)
	assert.Equal(t, "default", owners["agent-chat"].ProjectName)
	require.Len(t, owners, 2)
	for name, owner := range owners {
		if name != "agent-chat" {
			assert.Nil(t, owner, "the user's key %s has no owner", name)
		}
	}
	svc.SetBindingLookup(func(context.Context, string) ([]ModelBindingUse, error) { return nil, assert.AnError })
	_, err = svc.ListAPIKeys(context.Background(), org, ref)
	require.ErrorIs(t, err, assert.AnError)

	// The configuration revokes its own key.
	require.NoError(t, svc.RevokeAPIKey(ctx, org, ref, "agent-chat"))
	svc.SetBindingLookup(nil)
	list, err = svc.ListAPIKeys(context.Background(), org, ref)
	require.NoError(t, err)
	require.Len(t, list.Keys, 1)

	// An unknown endpoint, on every call.
	missing := "missing-endpoint"
	_, err = svc.CreateAPIKey(ctx, org, missing, &gwmodels.CreateAPIKeyRequest{Name: "k"})
	require.ErrorIs(t, err, gwerr.ErrModelEndpointNotFound)
	_, err = svc.RotateAPIKey(ctx, org, missing, "k", &gwmodels.RotateAPIKeyRequest{})
	require.ErrorIs(t, err, gwerr.ErrModelEndpointNotFound)
	require.ErrorIs(t, svc.RevokeAPIKey(ctx, org, missing, "k"), gwerr.ErrModelEndpointNotFound)
	_, err = svc.ListAPIKeys(context.Background(), org, missing)
	require.ErrorIs(t, err, gwerr.ErrModelEndpointNotFound)
}

func TestCreatedKeyName(t *testing.T) {
	assert.Empty(t, createdKeyName(nil))
	assert.Equal(t, "named", createdKeyName(&gwmodels.CreateAPIKeyRequest{Name: "named", DisplayName: "Other"}))
	assert.Equal(t, "ci-runner", createdKeyName(&gwmodels.CreateAPIKeyRequest{DisplayName: "CI Runner"}))
	assert.Empty(t, createdKeyName(&gwmodels.CreateAPIKeyRequest{}))
}

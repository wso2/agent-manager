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

package repositories

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// storeProvider writes an identity provider row for the organization, enabled for AgentID when claims are given.
func storeProvider(t *testing.T, ou, handle, issuer string, claims ...string) models.IdentityProvider {
	t.Helper()
	idp := models.IdentityProvider{
		ID: NewID(), OUID: ou, Handle: handle, DisplayName: "IdP " + handle, Type: "custom",
		Config: models.IdentityProviderConfig{TokenEndpoint: "https://x.example.com/token", Issuer: issuer},
	}
	if len(claims) > 0 {
		idp.Config.AgentID = &models.IdentityProviderAgentID{Enabled: true, Claims: claims}
	}
	require.NoError(t, db.GetDB().Create(&idp).Error)
	return idp
}

func TestAgentIDProviderGuard(t *testing.T) {
	ou := newOrg(t)
	org := uuid.MustParse(ou)
	storeProvider(t, ou, "entra", testIssuer, "oid", "tid")
	storeProvider(t, ou, "plain", "https://plain.example.com")
	other := newOrg(t)
	storeProvider(t, other, "theirs", "https://theirs.example.com", "sub")

	assert.NoError(t, AgentIDProviderGuard(db.GetDB(), org, extID(testIssuer, "tid", "x", "oid", "y")))
	for name, identity := range map[string]*models.AgentIdentity{
		"a claim missing":        extID(testIssuer, "oid", "y"),
		"an extra claim":         extID(testIssuer, "oid", "y", "tid", "x", "sub", "z"),
		"another issuer":         extID("https://plain.example.com", "oid", "y", "tid", "x"),
		"a provider not enabled": extID("https://plain.example.com", "sub", "z"),
		"another organization's": extID("https://theirs.example.com", "sub", "z"),
	} {
		assert.ErrorIs(t, AgentIDProviderGuard(db.GetDB(), org, identity), utils.ErrAgentIDProviderChanged, name)
	}
}

// An agent identity save is refused when the provider was turned off or changed after the service checked it.
func TestAgentIdentitySaveIsHeldToTheProviderInItsTransaction(t *testing.T) {
	ctx := context.Background()
	repo := NewPlatformRepo(db.GetDB())
	ou := newOrg(t)
	_, err := repo.CreateProject(ctx, ou, CreateProjectInput{Name: "p"})
	require.NoError(t, err)
	idp := storeProvider(t, ou, "entra", testIssuer, "oid", "tid")

	in := CreateAgentInput{
		Name: "first", ProvisioningType: "external", IdentityGuard: AgentIDProviderGuard,
		Identity: extID(testIssuer, "oid", "1", "tid", "t"),
	}
	_, err = repo.CreateAgent(ctx, ou, "p", in)
	require.NoError(t, err)

	idp.Config.AgentID = &models.IdentityProviderAgentID{Enabled: false}
	require.NoError(t, db.GetDB().Model(&models.IdentityProvider{}).Where("id = ?", idp.ID).
		Update("config", dbx.JSON(idp.Config)).Error)
	in.Name, in.Identity = "second", extID(testIssuer, "oid", "2", "tid", "t")
	_, err = repo.CreateAgent(ctx, ou, "p", in)
	require.ErrorIs(t, err, utils.ErrAgentIDProviderChanged)
	exists, err := repo.AgentExists(ctx, ou, "p", "second")
	require.NoError(t, err)
	assert.False(t, exists, "a refused identity leaves no agent behind")
}

func TestGuardAgentIDSettingsWhileAgentsUseTheIssuer(t *testing.T) {
	ctx := context.Background()
	repo := NewPlatformRepo(db.GetDB())
	ou := newOrg(t)
	_, err := repo.CreateProject(ctx, ou, CreateProjectInput{Name: "p"})
	require.NoError(t, err)
	enabled := models.IdentityProviderConfig{
		Issuer: testIssuer, AgentID: &models.IdentityProviderAgentID{Enabled: true, Claims: []string{"oid", "tid"}},
	}
	moved := enabled
	moved.AgentID = &models.IdentityProviderAgentID{Enabled: true, Claims: []string{"oid"}}
	off := models.IdentityProviderConfig{Issuer: testIssuer}
	tx := db.GetDB()

	// No agent has an identity from the issuer: anything goes.
	for _, updated := range []*models.IdentityProviderConfig{&moved, &off, nil} {
		require.NoError(t, guardAgentIDSettings(tx, ou, enabled, updated))
	}

	require.NoError(t, createWithIdentity(ctx, repo, ou, "p", "bot", extID(testIssuer, "oid", "1", "tid", "t")))
	for name, updated := range map[string]*models.IdentityProviderConfig{
		"other claims": &moved, "turned off": &off, "deleted": nil,
	} {
		var refusal *utils.RefusalError
		err := guardAgentIDSettings(tx, ou, enabled, updated)
		require.ErrorAs(t, err, &refusal, name)
		assert.ErrorIs(t, err, utils.ErrIdentityProviderImmutable, name)
		assert.Equal(t, utils.AgentIDInUseMessage, err.Error(), name)
	}
	// Saving the same settings again, and a provider that never had AgentID, are not held.
	same := enabled
	require.NoError(t, guardAgentIDSettings(tx, ou, enabled, &same))
	require.NoError(t, guardAgentIDSettings(tx, ou, off, nil))
}

func TestGuardSoleAgentIDProvider(t *testing.T) {
	ou := newOrg(t)
	tx := db.GetDB()
	first := storeProvider(t, ou, "first", "https://first.example.com", "oid")
	second := models.IdentityProvider{
		OUID: ou, Handle: "second", Config: models.IdentityProviderConfig{
			Issuer: "https://second.example.com", AgentID: &models.IdentityProviderAgentID{Enabled: true, Claims: []string{"sub"}},
		},
	}

	var refusal *utils.RefusalError
	err := guardSoleAgentIDProvider(tx, &second)
	require.ErrorAs(t, err, &refusal)
	assert.ErrorIs(t, err, utils.ErrIdentityProviderImmutable)
	assert.Equal(t, utils.AgentIDProviderTakenMessage("IdP first"), err.Error())

	// The provider that has it can be saved again; one without AgentID is never held.
	assert.NoError(t, guardSoleAgentIDProvider(tx, &first))
	second.Config.AgentID = nil
	assert.NoError(t, guardSoleAgentIDProvider(tx, &second))
}

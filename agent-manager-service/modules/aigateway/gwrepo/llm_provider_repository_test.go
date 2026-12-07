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
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwsecret"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwtest"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dberr"
)

func TestLLMProviderRepo_Update_NameAndVersion(t *testing.T) {
	for _, tt := range []struct {
		name         string
		otherVersion string
		updateName   string
		wantConflict bool
	}{
		{name: "free target pair despite old version collision", otherVersion: "v1.0", updateName: "Provider A"},
		{name: "duplicate target pair rolls back", otherVersion: "v2.0", updateName: "Provider A", wantConflict: true},
		{name: "version only without a rename", otherVersion: "v1.0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			gdb := db.GetDB()
			repo := NewLLMProviderRepo(gdb, gwtest.NewSecrets())
			orgUUID := newOrg(t)
			create := func(handle, name, version string) *gwmodels.LLMProvider {
				provider := &gwmodels.LLMProvider{
					Description:    "original description",
					TemplateHandle: "openai",
					Configuration: gwmodels.LLMProviderConfig{
						Name: name, Handle: handle, Version: version, Template: "openai",
					},
					Status: "CREATED",
				}
				require.NoError(t, repo.Create(gdb, provider, handle, name, version, orgUUID))
				return provider
			}
			create("provider-a", "Provider A", tt.otherVersion)
			provider := create("provider-b", "Provider B", "v1.0")
			updates := &gwmodels.LLMProvider{
				Description:    "updated description",
				TemplateHandle: "openai",
				Configuration: gwmodels.LLMProviderConfig{
					Name: tt.updateName, Handle: "provider-b", Version: "v2.0", Template: "openai",
				},
			}

			err := repo.Update(context.Background(), updates, provider.UUID.String(), orgUUID)
			if tt.wantConflict {
				require.True(t, dberr.IsDuplicateKey(err), "the name and version are taken: %v", err)
			} else {
				require.NoError(t, err)
			}

			stored, err := repo.GetByUUID(provider.UUID.String(), orgUUID)
			require.NoError(t, err)
			require.Equal(t, "provider-b", stored.Artifact.Handle)
			if tt.wantConflict {
				require.Equal(t, "Provider B", stored.Artifact.Name)
				require.Equal(t, "v1.0", stored.Artifact.Version)
				require.Equal(t, provider.Configuration, stored.Configuration)
				require.Equal(t, provider.Description, stored.Description)
			} else {
				expectedName := tt.updateName
				if expectedName == "" {
					expectedName = "Provider B"
				}
				require.Equal(t, expectedName, stored.Artifact.Name)
				require.Equal(t, "v2.0", stored.Artifact.Version)
				require.Equal(t, updates.Configuration, stored.Configuration)
				require.Equal(t, updates.Description, stored.Description)
			}
		})
	}
}

// TestLLMProviderRepo_Update_SyncsArtifactName guards against a regression
// where renaming a provider updated configuration.name (an internal JSONB
// field) but left artifacts.name untouched. Every read path — both the list
// and detail LLM provider responses — serves the display name from
// artifacts.name (see utils.ConvertModelToSpecLLMProvider{ListItem}Response),
// so without this sync a rename silently never shows up anywhere in the API.
func TestLLMProviderRepo_Update_SyncsArtifactName(t *testing.T) {
	gdb := db.GetDB()
	repo := NewLLMProviderRepo(gdb, gwtest.NewSecrets())
	orgUUID := newOrg(t)

	provider := &gwmodels.LLMProvider{
		TemplateHandle: "openai",
		Configuration: gwmodels.LLMProviderConfig{
			Name:     "Original Name",
			Handle:   "rename-sync-test-provider",
			Version:  "v1.0",
			Template: "openai",
		},
		Status: "CREATED",
	}
	require.NoError(t, repo.Create(gdb, provider, provider.Configuration.Handle,
		provider.Configuration.Name, provider.Configuration.Version, orgUUID))

	updates := &gwmodels.LLMProvider{
		Configuration: gwmodels.LLMProviderConfig{
			Name:     "Renamed Provider",
			Handle:   provider.Configuration.Handle,
			Version:  provider.Configuration.Version,
			Template: provider.Configuration.Template,
		},
	}
	require.NoError(t, repo.Update(context.Background(), updates, provider.UUID.String(), orgUUID))

	var artifact gwmodels.Artifact
	require.NoError(t, gdb.First(&artifact, "id = ?", provider.UUID).Error)
	require.Equal(t, "Renamed Provider", artifact.Name,
		"Update must sync the new name into mod_ai_gateway_artifacts.name — that's what every read path serves as the provider's display name")
}

// TestLLMProviderRepo_Update_EmptyNameLeavesArtifactNameUnchanged confirms an
// update that carries no name (Configuration.Name == "") does not blank out
// the artifact's existing name — ArtifactRepo.Update conditionally applies
// each field, so this only holds if callers keep passing "" rather than a
// literal empty-string overwrite.
func TestLLMProviderRepo_Update_EmptyNameLeavesArtifactNameUnchanged(t *testing.T) {
	gdb := db.GetDB()
	repo := NewLLMProviderRepo(gdb, gwtest.NewSecrets())
	orgUUID := newOrg(t)

	provider := &gwmodels.LLMProvider{
		TemplateHandle: "openai",
		Configuration: gwmodels.LLMProviderConfig{
			Name:     "Keep This Name",
			Handle:   "rename-sync-test-provider-2",
			Version:  "v1.0",
			Template: "openai",
		},
		Status: "CREATED",
	}
	require.NoError(t, repo.Create(gdb, provider, provider.Configuration.Handle,
		provider.Configuration.Name, provider.Configuration.Version, orgUUID))

	updates := &gwmodels.LLMProvider{
		Description: "updated description only",
		Configuration: gwmodels.LLMProviderConfig{
			Handle:   provider.Configuration.Handle,
			Version:  provider.Configuration.Version,
			Template: provider.Configuration.Template,
		},
	}
	require.NoError(t, repo.Update(context.Background(), updates, provider.UUID.String(), orgUUID))

	var artifact gwmodels.Artifact
	require.NoError(t, gdb.First(&artifact, "id = ?", provider.UUID).Error)
	require.Equal(t, "Keep This Name", artifact.Name)
}

// WithTx binds every read and write to the transaction, so a rolled-back create and update leave nothing.
func TestLLMProviderRepo_WithTx(t *testing.T) {
	gdb := db.GetDB()
	secrets := gwtest.NewSecrets()
	repo := NewLLMProviderRepo(gdb, secrets)
	orgUUID := newOrg(t)
	rollback := errors.New("roll back")
	provider := &gwmodels.LLMProvider{
		TemplateHandle: "openai",
		Configuration:  gwmodels.LLMProviderConfig{Name: "In tx", Handle: "in-tx", Version: "v1.0", Template: "openai"},
	}

	err := gdb.Transaction(func(tx *gorm.DB) error {
		inTx := repo.WithTx(tx)
		require.NoError(t, inTx.Create(tx, provider, "in-tx", "In tx", "v1.0", orgUUID))
		stored, err := inTx.GetByUUID(provider.UUID.String(), orgUUID)
		require.NoError(t, err)
		stored.Description = "updated in tx"
		require.NoError(t, inTx.Update(context.Background(), stored, provider.UUID.String(), orgUUID))
		return rollback
	})

	require.ErrorIs(t, err, rollback)
	_, err = repo.GetByUUID(provider.UUID.String(), orgUUID)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

// seedProviderWithKey stores a provider on handle whose upstream key, sealed into secrets, is key.
func seedProviderWithKey(
	t *testing.T, repo LLMProviderRepository, orgUUID, handle, key string,
) *gwmodels.LLMProvider {
	t.Helper()
	provider := &gwmodels.LLMProvider{
		Description: "original", TemplateHandle: "gemini", OpenAPISpec: "openapi: 3.0.0", ModelList: `[{"id":"m1"}]`,
		Configuration: gwmodels.LLMProviderConfig{
			Name: "Stored", Handle: handle, Version: "v1.0", Template: "gemini",
			Upstream: &gwmodels.UpstreamConfig{Main: &gwmodels.UpstreamEndpoint{
				URL: "https://stored.example.com", Auth: &gwmodels.UpstreamAuth{Value: &key},
			}},
		},
		Status: "CREATED",
	}
	require.NoError(t, repo.Create(db.GetDB(), provider, handle, "Stored", "v1.0", orgUUID))
	return provider
}

// UpdateDetails writes only the description, OpenAPI spec and model list: the runtime, its credential and the
// artifact stay as stored.
func TestLLMProviderRepo_UpdateDetailsLeavesTheRuntime(t *testing.T) {
	secrets := gwtest.NewSecrets()
	repo := NewLLMProviderRepo(db.GetDB(), secrets)
	orgUUID := newOrg(t)
	provider := seedProviderWithKey(t, repo, orgUUID, "details", "sk-stored")
	before, err := repo.GetByUUID(provider.UUID.String(), orgUUID)
	require.NoError(t, err)
	// A runtime without the credential: a full write would delete the sealed key.
	edit := &gwmodels.LLMProvider{
		Description: "edited", OpenAPISpec: "openapi: 3.1.0", ModelList: `[{"id":"m2"}]`, TemplateHandle: "openai",
		Configuration: gwmodels.LLMProviderConfig{
			Name: "Renamed", Handle: "details", Version: "v9.9", Template: "openai",
			Upstream: &gwmodels.UpstreamConfig{Main: &gwmodels.UpstreamEndpoint{URL: "https://other.example.com"}},
		},
	}

	require.NoError(t, repo.UpdateDetails(context.Background(), edit, provider.UUID.String(), orgUUID))

	got, err := repo.GetByUUID(provider.UUID.String(), orgUUID)
	require.NoError(t, err)
	require.Equal(t, "edited", got.Description)
	require.Equal(t, "openapi: 3.1.0", got.OpenAPISpec)
	require.Equal(t, `[{"id":"m2"}]`, got.ModelList)
	require.Equal(t, before.TemplateHandle, got.TemplateHandle)
	require.Equal(t, before.Configuration, got.Configuration)
	require.Equal(t, before.Artifact.Name, got.Artifact.Name)
	require.Equal(t, before.Artifact.Version, got.Artifact.Version)
	require.True(t, got.Artifact.UpdatedAt.After(before.Artifact.UpdatedAt), "the edit moves the provider's last update")
	stored, err := secrets.Get(context.Background(), orgUUID, gwsecret.LLMProvider(provider.UUID))
	require.NoError(t, err)
	require.Equal(t, "sk-stored", stored)

	err = repo.UpdateDetails(context.Background(), edit, provider.UUID.String(), newOrg(t))
	require.ErrorIs(t, err, gorm.ErrRecordNotFound, "another organization's provider is not found")
}

// UpdateRuntime writes the template, configuration, credential and artifact name and version, and leaves what
// UpdateDetails wrote meanwhile.
func TestLLMProviderRepo_UpdateRuntimeLeavesTheDetails(t *testing.T) {
	secrets := gwtest.NewSecrets()
	repo := NewLLMProviderRepo(db.GetDB(), secrets)
	orgUUID := newOrg(t)
	provider := seedProviderWithKey(t, repo, orgUUID, "runtime", "sk-stored")
	require.NoError(t, repo.UpdateDetails(context.Background(), &gwmodels.LLMProvider{
		Description: "edited", OpenAPISpec: "openapi: 3.1.0", ModelList: `[{"id":"m2"}]`,
	}, provider.UUID.String(), orgUUID))
	rotated := "sk-rotated"
	pushed := &gwmodels.LLMProvider{
		Description: "original", OpenAPISpec: "openapi: 3.0.0", ModelList: `[{"id":"m1"}]`, TemplateHandle: "openai",
		Configuration: gwmodels.LLMProviderConfig{
			Name: "Renamed", Handle: "runtime", Version: "v2.0", Template: "openai",
			Upstream: &gwmodels.UpstreamConfig{Main: &gwmodels.UpstreamEndpoint{
				URL: "https://pushed.example.com", Auth: &gwmodels.UpstreamAuth{Value: &rotated},
			}},
		},
	}

	require.NoError(t, repo.UpdateRuntime(context.Background(), pushed, provider.UUID.String(), orgUUID))

	got, err := repo.GetByUUID(provider.UUID.String(), orgUUID)
	require.NoError(t, err)
	require.Equal(t, "edited", got.Description)
	require.Equal(t, "openapi: 3.1.0", got.OpenAPISpec)
	require.Equal(t, `[{"id":"m2"}]`, got.ModelList)
	require.Equal(t, "openai", got.TemplateHandle)
	require.Equal(t, "https://pushed.example.com", got.Configuration.Upstream.Main.URL)
	require.Nil(t, got.Configuration.Upstream.Main.Auth.Value)
	require.Equal(t, "Renamed", got.Artifact.Name)
	require.Equal(t, "v2.0", got.Artifact.Version)
	stored, err := secrets.Get(context.Background(), orgUUID, gwsecret.LLMProvider(provider.UUID))
	require.NoError(t, err)
	require.Equal(t, rotated, stored)
}

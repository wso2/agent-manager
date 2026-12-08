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
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/modules/aigateway/gwmodels"
)

// TestLLMProviderTemplateRepo_UpdateKeepsTemplateReadable guards against an
// update storing the template's already-encoded configuration as a JSON
// string, after which every read of the template, and the org's template
// list, failed to decode it.
func TestLLMProviderTemplateRepo_UpdateKeepsTemplateReadable(t *testing.T) {
	ou := newOrg(t)
	repo := NewLLMProviderTemplateRepo(db.GetDB())

	require.NoError(t, repo.Create(&gwmodels.LLMProviderTemplate{
		OUID: ou, Handle: "custom-tpl", Name: "Custom",
		Metadata: &gwmodels.LLMProviderTemplateMetadata{EndpointURL: "https://llm.example.test/v1"},
	}))
	require.NoError(t, repo.Update(&gwmodels.LLMProviderTemplate{
		OUID: ou, Handle: "custom-tpl", Name: "Custom", Description: "updated",
		Metadata: &gwmodels.LLMProviderTemplateMetadata{EndpointURL: "https://llm.example.test/v2"},
	}))

	got, err := repo.GetByHandle("custom-tpl", ou)
	require.NoError(t, err)
	require.Equal(t, "updated", got.Description)
	require.NotNil(t, got.Metadata)
	require.Equal(t, "https://llm.example.test/v2", got.Metadata.EndpointURL)
}

// A template is dated now unless its creation time is given, as for one a gateway created; Update dates a change now.
func TestLLMProviderTemplateRepo_Dates(t *testing.T) {
	ou := newOrg(t)
	repo := NewLLMProviderTemplateRepo(db.GetDB())
	before := time.Now().Add(-time.Second)

	fresh := &gwmodels.LLMProviderTemplate{OUID: ou, Handle: "fresh", Name: "Fresh"}
	require.NoError(t, repo.Create(fresh))
	got, err := repo.GetByHandle("fresh", ou)
	require.NoError(t, err)
	assert.True(t, got.CreatedAt.After(before))
	assert.True(t, got.CreatedAt.Equal(got.UpdatedAt))

	made := time.Date(2026, 11, 20, 15, 30, 0, 123456789, time.FixedZone("IST", 5*3600+1800))
	dated := &gwmodels.LLMProviderTemplate{OUID: ou, Handle: "dated", Name: "Dated", CreatedAt: made}
	require.NoError(t, repo.Create(dated))
	got, err = repo.GetByHandle("dated", ou)
	require.NoError(t, err)
	want := made.UTC().Truncate(time.Microsecond)
	assert.True(t, want.Equal(got.CreatedAt), "created at %s", got.CreatedAt)
	assert.True(t, want.Equal(got.UpdatedAt), "updated at %s", got.UpdatedAt)

	require.NoError(t, repo.Update(got))
	got, err = repo.GetByHandle("dated", ou)
	require.NoError(t, err)
	assert.True(t, got.UpdatedAt.After(before))
	assert.True(t, want.Equal(got.CreatedAt))
}

// UpdateIfNewer writes only a change dated after the stored one, so an older change never replaces a newer one,
// whichever commits last. Instants compare whatever zone they are given in.
func TestLLMProviderTemplateRepo_UpdateIfNewer(t *testing.T) {
	ou := newOrg(t)
	repo := NewLLMProviderTemplateRepo(db.GetDB())
	ist := time.FixedZone("IST", 5*3600+1800)
	stored := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	require.NoError(t, repo.Create(&gwmodels.LLMProviderTemplate{OUID: ou, Handle: "acme", Name: "Stored", CreatedAt: stored}))
	read := func() *gwmodels.LLMProviderTemplate {
		t.Helper()
		tpl, err := repo.GetByHandle("acme", ou)
		require.NoError(t, err)
		return tpl
	}
	attempt := func(name string, at time.Time) bool {
		t.Helper()
		tpl := read()
		tpl.Name = name
		wrote, err := repo.UpdateIfNewer(tpl, at)
		require.NoError(t, err)
		return wrote
	}

	for name, at := range map[string]time.Time{
		"older":                          stored.Add(-time.Hour),
		"the same instant":               stored,
		"the same instant in a zone":     stored.In(ist),
		"newer only below a microsecond": stored.Add(500 * time.Nanosecond),
	} {
		assert.False(t, attempt(name, at), name)
		kept := read()
		assert.Equal(t, "Stored", kept.Name, name)
		assert.True(t, stored.Equal(kept.UpdatedAt), name)
	}

	newer := stored.Add(time.Hour).In(ist)
	assert.True(t, attempt("Newer", newer))
	got := read()
	assert.Equal(t, "Newer", got.Name)
	assert.True(t, newer.Equal(got.UpdatedAt))
	assert.True(t, stored.Equal(got.CreatedAt))

	// An older change that lost the race finds nothing to update.
	assert.False(t, attempt("Late but older", stored.Add(30*time.Minute)))
	assert.Equal(t, "Newer", read().Name)

	// AMP's own edit dates the template now: a change from before it is kept out, one from after it is written.
	require.NoError(t, repo.Update(read()))
	assert.False(t, attempt("Before the edit", time.Now().Add(-time.Minute)))
	assert.True(t, attempt("After the edit", time.Now().Add(time.Minute)))

	wrote, err := repo.UpdateIfNewer(&gwmodels.LLMProviderTemplate{OUID: ou, Handle: "missing"}, newer)
	require.NoError(t, err, "a template that is gone is not an error")
	assert.False(t, wrote)
}

// UpdateDescription writes the description alone: the date, the name and the configuration stay as they were.
func TestLLMProviderTemplateRepo_UpdateDescription(t *testing.T) {
	ou := newOrg(t)
	repo := NewLLMProviderTemplateRepo(db.GetDB())
	stored := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	require.NoError(t, repo.Create(&gwmodels.LLMProviderTemplate{
		OUID: ou, Handle: "acme", Name: "Acme", Description: "old", CreatedAt: stored,
		PromptTokens: &gwmodels.ExtractionIdentifier{Location: "payload", Identifier: "$.p"},
	}))
	before, err := repo.GetByHandle("acme", ou)
	require.NoError(t, err)

	require.NoError(t, repo.UpdateDescription("acme", ou, "new"))

	after, err := repo.GetByHandle("acme", ou)
	require.NoError(t, err)
	assert.Equal(t, "new", after.Description)
	assert.Equal(t, "Acme", after.Name)
	assert.Equal(t, before.PromptTokens, after.PromptTokens)
	assert.True(t, stored.Equal(after.UpdatedAt), "updated at %s", after.UpdatedAt)

	assert.ErrorIs(t, repo.UpdateDescription("missing", ou, "x"), gorm.ErrRecordNotFound)
	assert.ErrorIs(t, repo.UpdateDescription("acme", newOrg(t), "x"), gorm.ErrRecordNotFound, "another organization's template")
}

// The importer's write leaves the description, which AMP owns, so an edit saved after the importer's read stays.
func TestLLMProviderTemplateRepo_UpdateIfNewerKeepsTheDescription(t *testing.T) {
	ou := newOrg(t)
	repo := NewLLMProviderTemplateRepo(db.GetDB())
	stored := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	require.NoError(t, repo.Create(&gwmodels.LLMProviderTemplate{
		OUID: ou, Handle: "acme", Name: "Stored", Description: "old", CreatedAt: stored, Origin: gwmodels.OriginGatewayAPI,
	}))
	read, err := repo.GetByHandle("acme", ou)
	require.NoError(t, err)
	require.NoError(t, repo.UpdateDescription("acme", ou, "new"))
	read.Name = "Pushed"

	wrote, err := repo.UpdateIfNewer(read, stored.Add(time.Hour))

	require.NoError(t, err)
	assert.True(t, wrote)
	got, err := repo.GetByHandle("acme", ou)
	require.NoError(t, err)
	assert.Equal(t, "Pushed", got.Name)
	assert.Equal(t, "new", got.Description)

	// AMP's own edit still writes it.
	got.Description = "edited"
	require.NoError(t, repo.Update(got))
	edited, err := repo.GetByHandle("acme", ou)
	require.NoError(t, err)
	assert.Equal(t, "edited", edited.Description)
}

// AMP's own edit dates the template to the microsecond, the precision the importer compares at.
func TestLLMProviderTemplateRepo_UpdateStampsMicroseconds(t *testing.T) {
	ou := newOrg(t)
	repo := NewLLMProviderTemplateRepo(db.GetDB())
	tpl := &gwmodels.LLMProviderTemplate{OUID: ou, Handle: "acme", Name: "Acme"}
	require.NoError(t, repo.Create(tpl))

	require.NoError(t, repo.Update(tpl))

	assert.Zero(t, tpl.UpdatedAt.Nanosecond()%1000)
	assert.Equal(t, time.UTC, tpl.UpdatedAt.Location())
}

// WithTx binds every read and write to the transaction, so a rolled-back one leaves nothing.
func TestLLMProviderTemplateRepo_WithTx(t *testing.T) {
	ou := newOrg(t)
	gdb := db.GetDB()
	repo := NewLLMProviderTemplateRepo(gdb)
	rollback := errors.New("roll back")

	err := gdb.Transaction(func(tx *gorm.DB) error {
		inTx := repo.WithTx(tx)
		require.NoError(t, inTx.Create(&gwmodels.LLMProviderTemplate{OUID: ou, Handle: "in-tx", Name: "In tx"}))
		got, err := inTx.GetByHandle("in-tx", ou)
		require.NoError(t, err)
		wrote, err := inTx.UpdateIfNewer(got, time.Now().Add(time.Hour))
		require.NoError(t, err)
		require.True(t, wrote)
		return rollback
	})

	require.ErrorIs(t, err, rollback)
	_, err = repo.GetByHandle("in-tx", ou)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
}

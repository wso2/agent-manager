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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/wso2/agent-manager/agent-manager-service/coreext"
	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

const testIssuer = "https://idp.example.com/"

func extID(issuer string, kv ...string) *models.AgentIdentity {
	out := &models.AgentIdentity{Source: models.AgentIdentitySourceTrustedIdP, Issuer: issuer}
	for i := 0; i+1 < len(kv); i += 2 {
		out.Claims = append(out.Claims, models.AgentIdentityClaim{Claim: kv[i], Value: kv[i+1]})
	}
	c := out.Canonical()
	return &c
}

func createWithIdentity(ctx context.Context, repo PlatformRepository, ou, project, name string, identity *models.AgentIdentity) error {
	_, err := repo.CreateAgent(ctx, ou, project, CreateAgentInput{Name: name, ProvisioningType: "external", Identity: identity})
	return err
}

func identityRows(t *testing.T, ou string) int64 {
	t.Helper()
	var n int64
	require.NoError(t, db.GetDB().Model(&models.AgentIdentityRow{}).Where("org_id = ?", ou).Count(&n).Error)
	return n
}

func TestAgentExternalIdentityLifecycle(t *testing.T) {
	ctx := context.Background()
	repo := NewPlatformRepo(db.GetDB())
	ou := newOrg(t)
	_, err := repo.CreateProject(ctx, ou, CreateProjectInput{Name: "p"})
	require.NoError(t, err)
	h := &recordingHost{}
	coreext.Set(h)
	t.Cleanup(func() { coreext.Set(nil) })

	require.NoError(t, createWithIdentity(ctx, repo, ou, "p", "a1", extID(testIssuer, "sub", "1", "tid", "t")))
	got, err := repo.GetAgent(ctx, ou, "p", "a1")
	require.NoError(t, err)
	require.NotNil(t, got.Identity)
	assert.Equal(t, testIssuer, got.Identity.Issuer, "the issuer is kept exactly, trailing slash included")
	assert.Equal(t, []models.AgentIdentityClaim{{Claim: "sub", Value: "1"}, {Claim: "tid", Value: "t"}}, got.Identity.Claims)
	list, err := repo.ListAgents(ctx, ou, "p")
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.NotNil(t, list[0].Identity)
	require.Len(t, h.events, 1)
	assert.Contains(t, string(h.events[0].Data), `"issuer":"https://idp.example.com/"`)

	var row models.AgentIdentityRow
	require.NoError(t, db.GetDB().Where("org_id = ?", ou).First(&row).Error)
	assert.Equal(t, got.Identity.Hash(), row.ClaimsHash)

	_, err = repo.CreateAgent(ctx, ou, "p", CreateAgentInput{Name: "plain", ProvisioningType: "external"})
	require.NoError(t, err)
	plain, err := repo.GetAgent(ctx, ou, "p", "plain")
	require.NoError(t, err)
	assert.Nil(t, plain.Identity)

	// Update: unchanged and replaced identities raise agent.updated; removal is refused.
	changed, err := repo.UpdateAgentBasicInfo(ctx, ou, "p", "a1", UpdateAgentInput{DisplayName: "A1", SetIdentity: true, Identity: extID(testIssuer, "tid", "t", "sub", "1")})
	require.NoError(t, err)
	assert.False(t, changed, "the same claims in another order are the same identity")
	changed, err = repo.UpdateAgentBasicInfo(ctx, ou, "p", "a1", UpdateAgentInput{DisplayName: "A1", SetIdentity: true, Identity: extID("https://other.example.com", "sub", "9")})
	require.NoError(t, err)
	assert.True(t, changed)
	last := h.events[len(h.events)-1]
	assert.Equal(t, modkit.EventAgentUpdated, last.Type)
	var data map[string]any
	require.NoError(t, json.Unmarshal(last.Data, &data))
	assert.Equal(t, true, data["identityChanged"])
	got, err = repo.GetAgent(ctx, ou, "p", "a1")
	require.NoError(t, err)
	assert.Equal(t, "https://other.example.com", got.Identity.Issuer)
	assert.Equal(t, "A1", got.DisplayName)
	assert.Equal(t, int64(1), identityRows(t, ou), "replaced in place")

	changed, err = repo.UpdateAgentBasicInfo(ctx, ou, "p", "a1", UpdateAgentInput{DisplayName: "A1", SetIdentity: true})
	require.ErrorIs(t, err, utils.ErrImmutableFieldChange)
	assert.False(t, changed)
	got, err = repo.GetAgent(ctx, ou, "p", "a1")
	require.NoError(t, err)
	require.NotNil(t, got.Identity)
	assert.Equal(t, "https://other.example.com", got.Identity.Issuer)
	assert.Equal(t, int64(1), identityRows(t, ou))

	require.NoError(t, createWithIdentity(ctx, repo, ou, "p", "a2", extID(testIssuer, "sub", "2")))
	assert.Equal(t, int64(2), identityRows(t, ou))
	require.NoError(t, deleteTestAgent(ctx, repo, ou, "p", "a2"))
	assert.Equal(t, int64(1), identityRows(t, ou))
	assert.Equal(t, modkit.EventAgentDeleted, h.events[len(h.events)-1].Type)
}

func TestAgentExternalIdentityConflicts(t *testing.T) {
	ctx := context.Background()
	repo := NewPlatformRepo(db.GetDB())
	ou := newOrg(t)
	_, err := repo.CreateProject(ctx, ou, CreateProjectInput{Name: "p"})
	require.NoError(t, err)
	require.NoError(t, createWithIdentity(ctx, repo, ou, "p", "base", extID(testIssuer, "sub", "1", "tid", "t")))

	for _, tc := range []struct {
		name     string
		identity *models.AgentIdentity
		conflict bool
	}{
		{"equal", extID(testIssuer, "tid", "t", "sub", "1"), true},
		{"subset", extID(testIssuer, "sub", "1"), true},
		{"superset", extID(testIssuer, "sub", "1", "tid", "t", "azp", "x"), true},
		{"shared key agrees", extID(testIssuer, "tid", "t", "azp", "x"), true},
		{"disjoint keys", extID(testIssuer, "azp", "x"), true},
		{"shared key disagrees", extID(testIssuer, "sub", "2", "tid", "t"), false},
		{"other issuer", extID("https://idp.example.com", "sub", "1", "tid", "t"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := "c-" + uuid.NewString()[:8]
			err := createWithIdentity(ctx, repo, ou, "p", name, tc.identity)
			if !tc.conflict {
				require.NoError(t, err)
				require.NoError(t, deleteTestAgent(ctx, repo, ou, "p", name))
				return
			}
			require.ErrorIs(t, err, utils.ErrAgentIdentityConflict)
			exists, err := repo.AgentExists(ctx, ou, "p", name)
			require.NoError(t, err)
			assert.False(t, exists, "a refused identity leaves no agent behind")
		})
	}

	t.Run("update into a conflict is refused and changes nothing", func(t *testing.T) {
		require.NoError(t, createWithIdentity(ctx, repo, ou, "p", "other", extID(testIssuer, "sub", "5")))
		_, err := repo.UpdateAgentBasicInfo(ctx, ou, "p", "other", UpdateAgentInput{DisplayName: "changed", SetIdentity: true, Identity: extID(testIssuer, "sub", "1")})
		require.ErrorIs(t, err, utils.ErrAgentIdentityConflict)
		got, err := repo.GetAgent(ctx, ou, "p", "other")
		require.NoError(t, err)
		assert.Equal(t, "other", got.DisplayName, "the transaction rolled back")
		assert.Equal(t, "5", got.Identity.Claims[0].Value)
	})

	t.Run("another org may use the same identity", func(t *testing.T) {
		ou2 := newOrg(t)
		_, err := repo.CreateProject(ctx, ou2, CreateProjectInput{Name: "p"})
		require.NoError(t, err)
		require.NoError(t, createWithIdentity(ctx, repo, ou2, "p", "base", extID(testIssuer, "sub", "1", "tid", "t")))
	})
}

// Two writes of overlapping identities at once: the issuer lock lets exactly one through.
func TestAgentExternalIdentityConcurrentCreates(t *testing.T) {
	ctx := context.Background()
	repo := NewPlatformRepo(db.GetDB())
	ou := newOrg(t)
	_, err := repo.CreateProject(ctx, ou, CreateProjectInput{Name: "p"})
	require.NoError(t, err)

	const n = 4
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Each adds a claim of its own name, so no two are equal (the key on claims_hash can't refuse them)
			// yet every pair agrees on sub: only the lock and the overlap check refuse them.
			suffix := string(rune('a' + i))
			errs[i] = createWithIdentity(ctx, repo, ou, "p", "race-"+suffix, extID(testIssuer, "sub", "1", "k"+suffix, "v"))
		}()
	}
	wg.Wait()
	ok, refused := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, utils.ErrAgentIdentityConflict):
			refused++
		default:
			t.Fatalf("unexpected error: %v", err)
		}
	}
	assert.Equal(t, 1, ok)
	assert.Equal(t, n-1, refused)
	assert.Equal(t, int64(1), identityRows(t, ou))
}

func TestCoreReadAPIAgentIdentity(t *testing.T) {
	ctx := context.Background()
	repo := NewPlatformRepo(db.GetDB())
	ou := newOrg(t)
	_, err := repo.CreateProject(ctx, ou, CreateProjectInput{Name: "p"})
	require.NoError(t, err)
	require.NoError(t, createWithIdentity(ctx, repo, ou, "p", "with", extID(testIssuer, "sub", "1")))
	_, err = repo.CreateAgent(ctx, ou, "p", CreateAgentInput{Name: "without", ProvisioningType: "external"})
	require.NoError(t, err)

	api := NewCoreReadAPI(db.GetDB(), nil, nil)
	agents, err := api.ListAgents(ctx, ou, "")
	require.NoError(t, err)
	require.Len(t, agents, 2)
	byName := map[string]modkit.Agent{}
	for _, a := range agents {
		byName[a.Name] = a
	}
	require.NotNil(t, byName["with"].Identity)
	assert.Equal(t, testIssuer, byName["with"].Identity.Issuer)
	assert.Equal(t, []modkit.AgentIdentityClaim{{Claim: "sub", Value: "1"}}, byName["with"].Identity.Claims)
	assert.Nil(t, byName["without"].Identity)

	one, err := api.GetAgentByName(ctx, ou, "p", "with")
	require.NoError(t, err)
	require.NotNil(t, one.Identity)
	one, err = api.GetAgent(ctx, ou, one.ID)
	require.NoError(t, err)
	require.NotNil(t, one.Identity)

	tx := db.GetDB().Begin()
	defer tx.Rollback()
	locked, err := api.LockAgent(ctx, tx, ou, one.ID)
	require.NoError(t, err)
	require.NotNil(t, locked.Identity)
}

func TestAgentExternalIdentityKeptByAnUpdate(t *testing.T) {
	ctx := context.Background()
	repo := NewPlatformRepo(db.GetDB())
	ou := newOrg(t)
	_, err := repo.CreateProject(ctx, ou, CreateProjectInput{Name: "p"})
	require.NoError(t, err)
	h := &recordingHost{}
	coreext.Set(h)
	t.Cleanup(func() { coreext.Set(nil) })
	require.NoError(t, createWithIdentity(ctx, repo, ou, "p", "kept", extID(testIssuer, "sub", "1")))
	var before models.AgentIdentityRow
	require.NoError(t, db.GetDB().Where("org_id = ?", ou).First(&before).Error)

	changed, err := repo.UpdateAgentBasicInfo(ctx, ou, "p", "kept", UpdateAgentInput{DisplayName: "Kept"})
	require.NoError(t, err)
	assert.False(t, changed)
	var after models.AgentIdentityRow
	require.NoError(t, db.GetDB().Where("org_id = ?", ou).First(&after).Error)
	assert.Equal(t, before.UpdatedAt, after.UpdatedAt, "the row is not written")
	last := h.events[len(h.events)-1]
	assert.Equal(t, modkit.EventAgentUpdated, last.Type)
	assert.Contains(t, string(last.Data), `"identity":{`, "the event still carries the kept identity")
	assert.Contains(t, string(last.Data), `"identityChanged":false`)
}

// A Thunder binding write-ahead and setting an external identity lock the same
// agent row and check for each other, so an agent never ends with both.
func TestAgentExternalIdentityAndThunderBindingNeverBoth(t *testing.T) {
	ctx := context.Background()
	repo := NewPlatformRepo(db.GetDB())
	bindings := NewAgentThunderClientRepo(db.GetDB())
	ou := newOrg(t)
	_, err := repo.CreateProject(ctx, ou, CreateProjectInput{Name: "p"})
	require.NoError(t, err)
	envOf(t, ou, models.DefaultEnvironmentName)

	// A binding is refused for an agent that already has an external identity.
	require.NoError(t, createWithIdentity(ctx, repo, ou, "p", "ext", extID(testIssuer, "sub", "ext")))
	err = bindings.Upsert(ctx, &models.AgentThunderClient{
		OUID: ou, ProjectName: "p", AgentName: "ext",
		EnvironmentName: models.DefaultEnvironmentName, Status: models.AgentThunderStatusPending,
	})
	require.ErrorIs(t, err, utils.ErrAgentAccessDecidedByIdP)

	for i := 0; i < 10; i++ {
		name := "race-" + uuid.NewString()[:8]
		_, err := repo.CreateAgent(ctx, ou, "p", CreateAgentInput{Name: name, ProvisioningType: "external"})
		require.NoError(t, err)
		var wg sync.WaitGroup
		var setErr, bindErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, setErr = repo.UpdateAgentBasicInfo(ctx, ou, "p", name,
				UpdateAgentInput{DisplayName: name, SetIdentity: true, Identity: extID(testIssuer, "sub", name)})
		}()
		go func() {
			defer wg.Done()
			bindErr = bindings.Upsert(ctx, &models.AgentThunderClient{
				OUID: ou, ProjectName: "p", AgentName: name,
				EnvironmentName: models.DefaultEnvironmentName, Status: models.AgentThunderStatusPending,
			})
		}()
		wg.Wait()
		if setErr != nil {
			require.ErrorIs(t, setErr, utils.ErrAgentHasAMPCredentials)
		}
		if bindErr != nil {
			require.ErrorIs(t, bindErr, utils.ErrAgentAccessDecidedByIdP)
		}
		got, err := repo.GetAgent(ctx, ou, "p", name)
		require.NoError(t, err)
		rows, err := bindings.FindByAgent(ctx, ou, "p", name)
		require.NoError(t, err)
		assert.False(t, got.Identity != nil && len(rows) > 0, "agent %s ended with both an external identity and a Thunder binding", name)
		assert.True(t, got.Identity != nil || len(rows) > 0, "one of the two writes succeeds")
	}
}

func TestDeletingAgentRefusesIdentityAndBasicUpdates(t *testing.T) {
	ctx := context.Background()
	repo := NewPlatformRepo(db.GetDB())
	ou := newOrg(t)
	_, err := repo.CreateProject(ctx, ou, CreateProjectInput{Name: "p"})
	require.NoError(t, err)
	_, err = repo.CreateAgent(ctx, ou, "p", CreateAgentInput{Name: "deleting", ProvisioningType: "external"})
	require.NoError(t, err)
	validatedAt, err := repo.CheckDeleteAgent(ctx, ou, "p", "deleting")
	require.NoError(t, err)
	require.NoError(t, repo.MarkAgentDeleting(ctx, ou, "p", validatedAt))
	_, err = repo.UpdateAgentBasicInfo(ctx, ou, "p", "deleting", UpdateAgentInput{
		DisplayName: "changed", SetIdentity: true, Identity: extID(testIssuer, "sub", "deleting"),
	})
	require.ErrorIs(t, err, utils.ErrResourceBeingDeleted)
	_, err = repo.UpdateAgentBasicInfo(ctx, ou, "p", "deleting", UpdateAgentInput{DisplayName: "changed"})
	require.ErrorIs(t, err, utils.ErrResourceBeingDeleted)
	got, err := repo.GetAgent(ctx, ou, "p", "deleting")
	require.NoError(t, err)
	assert.Nil(t, got.Identity)
	assert.NotEqual(t, "changed", got.DisplayName)
	require.NoError(t, repo.DeleteMarkedAgent(ctx, ou, "p", validatedAt))
}

func TestDeleteValidationCannotMarkChangedIdentity(t *testing.T) {
	ctx := context.Background()
	repo := NewPlatformRepo(db.GetDB())
	ou := newOrg(t)
	_, err := repo.CreateProject(ctx, ou, CreateProjectInput{Name: "validate"})
	require.NoError(t, err)
	_, err = repo.CreateAgent(ctx, ou, "validate", CreateAgentInput{Name: "bot", ProvisioningType: "external"})
	require.NoError(t, err)
	validatedAt, err := repo.CheckDeleteAgent(ctx, ou, "validate", "bot")
	require.NoError(t, err)
	_, err = repo.UpdateAgentBasicInfo(ctx, ou, "validate", "bot", UpdateAgentInput{
		DisplayName: "Changed", SetIdentity: true, Identity: extID(testIssuer, "sub", "bot"),
	})
	require.NoError(t, err)
	require.ErrorIs(t, repo.MarkAgentDeleting(ctx, ou, "validate", validatedAt), httpx.ErrConflict)
	got, err := repo.GetAgent(ctx, ou, "validate", "bot")
	require.NoError(t, err)
	require.NotNil(t, got.Identity)
	assert.Equal(t, "Changed", got.DisplayName)
	currentAt, err := repo.CheckDeleteAgent(ctx, ou, "validate", "bot")
	require.NoError(t, err)
	require.NoError(t, repo.MarkAgentDeleting(ctx, ou, "validate", currentAt))
}

func TestDeleteMarkedAgentDoesNotDeleteReplacementWithSameName(t *testing.T) {
	ctx := context.Background()
	repo := NewPlatformRepo(db.GetDB())
	ou := newOrg(t)
	_, err := repo.CreateProject(ctx, ou, CreateProjectInput{Name: "reuse"})
	require.NoError(t, err)
	original, err := repo.CreateAgent(ctx, ou, "reuse", CreateAgentInput{Name: "bot", ProvisioningType: "external"})
	require.NoError(t, err)
	target, err := repo.CheckDeleteAgent(ctx, ou, "reuse", "bot")
	require.NoError(t, err)
	require.Equal(t, original.UUID, target.ID.String())
	require.NoError(t, repo.MarkAgentDeleting(ctx, ou, "reuse", target))

	// Another delete completes while the first request performs external cleanup.
	secondTarget, err := repo.CheckDeleteAgent(ctx, ou, "reuse", "bot")
	require.NoError(t, err)
	require.NoError(t, repo.MarkAgentDeleting(ctx, ou, "reuse", secondTarget))
	require.NoError(t, repo.DeleteMarkedAgent(ctx, ou, "reuse", secondTarget))
	replacement, err := repo.CreateAgent(ctx, ou, "reuse", CreateAgentInput{Name: "bot", ProvisioningType: "external"})
	require.NoError(t, err)
	require.NotEqual(t, original.UUID, replacement.UUID)

	require.ErrorIs(t, repo.MarkAgentDeleting(ctx, ou, "reuse", target), utils.ErrAgentNotFound)
	require.ErrorIs(t, repo.DeleteMarkedAgent(ctx, ou, "reuse", target), utils.ErrAgentNotFound)
	got, err := repo.GetAgent(ctx, ou, "reuse", "bot")
	require.NoError(t, err)
	require.Equal(t, replacement.UUID, got.UUID)
}

// With every statement logged, no claim value reaches the logs: identity rows and
// agent event payloads are logged without their parameters.
func TestAgentExternalIdentityClaimValuesStayOutOfSQLLogs(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	ctx := context.Background()
	repo := NewPlatformRepo(db.GetDB().Debug())
	ou := newOrg(t)
	_, err := repo.CreateProject(ctx, ou, CreateProjectInput{Name: "p"})
	require.NoError(t, err)
	host := &recordingHost{}
	coreext.Set(host)
	t.Cleanup(func() { coreext.Set(nil) })

	const secret, replaced = "private-claim-value-1", "private-claim-value-2"
	require.NoError(t, createWithIdentity(ctx, repo, ou, "p", "quiet", extID(testIssuer, "sub", secret)))
	_, err = repo.UpdateAgentBasicInfo(ctx, ou, "p", "quiet", UpdateAgentInput{DisplayName: "Q", SetIdentity: true, Identity: extID(testIssuer, "sub", replaced)})
	require.NoError(t, err)
	_, err = repo.GetAgent(ctx, ou, "p", "quiet")
	require.NoError(t, err)

	require.Contains(t, logs.String(), "[statement omitted]", "operation and timing are still logged")
	assert.NotContains(t, logs.String(), secret)
	assert.NotContains(t, logs.String(), replaced)
	var scanned string
	require.NoError(t, dbx.WithoutSQLValues(db.GetDB().Debug()).Raw("SELECT ?", secret).Scan(&scanned).Error)
	require.Equal(t, secret, scanned)
	require.Error(t, dbx.WithoutSQLValues(db.GetDB().Debug()).Raw("SELECT * FROM missing_identity_log_probe WHERE value = ?", replaced).Scan(&scanned).Error)
	assert.NotContains(t, logs.String(), secret)
	assert.NotContains(t, logs.String(), replaced)
	assert.NotContains(t, logs.String(), testIssuer)
}

// An identity provider's agent identity settings are locked while an agent has an identity from its issuer.
func TestIdentityProviderIssuerInUse(t *testing.T) {
	ctx := context.Background()
	repo := NewPlatformRepo(db.GetDB())
	idps := NewIdentityProviderRepository(db.GetDB(), nil)
	ou, otherOU := newOrg(t), newOrg(t)
	_, err := repo.CreateProject(ctx, ou, CreateProjectInput{Name: "p"})
	require.NoError(t, err)

	inUse, err := idps.IssuerInUse(ctx, ou, testIssuer)
	require.NoError(t, err)
	assert.False(t, inUse, "no agent has an identity yet")

	require.NoError(t, createWithIdentity(ctx, repo, ou, "p", "a1", extID(testIssuer, "oid", "1", "tid", "t")))
	inUse, err = idps.IssuerInUse(ctx, ou, testIssuer)
	require.NoError(t, err)
	assert.True(t, inUse)

	inUse, err = idps.IssuerInUse(ctx, ou, "https://idp.example.com")
	require.NoError(t, err)
	assert.False(t, inUse, "the issuer is compared exactly, trailing slash included")
	inUse, err = idps.IssuerInUse(ctx, otherOU, testIssuer)
	require.NoError(t, err)
	assert.False(t, inUse, "another organization's agents do not count")
}

// With an identity provider's fixed claims (oid and tid), agents share the tenant and differ by object:
// the same values on both claims are refused, the same tenant with another object is not.
func TestAgentExternalIdentityNeedsDistinctValuesForTheSameClaims(t *testing.T) {
	ctx := context.Background()
	repo := NewPlatformRepo(db.GetDB())
	ou := newOrg(t)
	_, err := repo.CreateProject(ctx, ou, CreateProjectInput{Name: "p"})
	require.NoError(t, err)
	require.NoError(t, createWithIdentity(ctx, repo, ou, "p", "first", extID(testIssuer, "oid", "obj-1", "tid", "tenant")))

	err = createWithIdentity(ctx, repo, ou, "p", "same", extID(testIssuer, "oid", "obj-1", "tid", "tenant"))
	require.ErrorIs(t, err, utils.ErrAgentIdentityConflict)
	require.NoError(t, createWithIdentity(ctx, repo, ou, "p", "same-tenant", extID(testIssuer, "oid", "obj-2", "tid", "tenant")))

	// Giving an existing agent the values another has is refused too, and changes nothing.
	_, err = repo.UpdateAgentBasicInfo(ctx, ou, "p", "same-tenant", UpdateAgentInput{
		SetIdentity: true, Identity: extID(testIssuer, "oid", "obj-1", "tid", "tenant"),
	})
	require.ErrorIs(t, err, utils.ErrAgentIdentityConflict)
	got, err := repo.GetAgent(ctx, ou, "p", "same-tenant")
	require.NoError(t, err)
	assert.Equal(t, "obj-2", got.Identity.Claims[0].Value)
}

// Registering an agent writes a Thunder binding per environment before any identity can be set. Bindings that
// were never provisioned must not stop the first identity; one that is, or may be, provisioned must.
func TestFirstIdentityReleasesUnprovisionedBindingsOnly(t *testing.T) {
	ctx := context.Background()
	repo := NewPlatformRepo(db.GetDB())
	bindings := NewAgentThunderClientRepo(db.GetDB())
	ou := newOrg(t)
	_, err := repo.CreateProject(ctx, ou, CreateProjectInput{Name: "p"})
	require.NoError(t, err)

	bind := func(name string) {
		_, err := repo.CreateAgent(ctx, ou, "p", CreateAgentInput{Name: name, ProvisioningType: "external"})
		require.NoError(t, err)
		require.NoError(t, bindings.Upsert(ctx, &models.AgentThunderClient{
			OUID: ou, ProjectName: "p", AgentName: name,
			EnvironmentName: models.DefaultEnvironmentName, Status: models.AgentThunderStatusPending,
		}))
	}
	setIdentity := func(name string) error {
		_, err := repo.UpdateAgentBasicInfo(ctx, ou, "p", name,
			UpdateAgentInput{DisplayName: name, SetIdentity: true, Identity: extID(testIssuer, "sub", name)})
		return err
	}
	rows := func(name string) int {
		found, err := bindings.FindByAgent(ctx, ou, "p", name)
		require.NoError(t, err)
		return len(found)
	}

	bind("pending")
	require.NoError(t, setIdentity("pending"))
	assert.Zero(t, rows("pending"), "the never-provisioned binding is released with the first identity")

	for name, status := range map[string]models.AgentThunderStatus{
		"in-progress": models.AgentThunderStatusInProgress, "completed": models.AgentThunderStatusCompleted,
		// Failed without ids: a created Thunder agent may exist, and this row is the only record of it.
		"failed-no-ids": models.AgentThunderStatusFailed,
	} {
		bind(name)
		require.NoError(t, db.GetDB().Model(&models.AgentThunderClient{}).
			Where("org_id = ? AND agent_id IN (?)", ou,
				db.GetDB().Model(&models.Agent{}).Select("id").Where("org_id = ? AND name = ?", ou, name)).
			Update("status", status).Error)
		require.ErrorIs(t, setIdentity(name), utils.ErrAgentHasAMPCredentials, name)
		assert.Equal(t, 1, rows(name), "a binding that is or may be provisioned is kept")
	}

	// Pending, but an attempt has been made (a lost response may have created the Thunder agent).
	bind("attempted")
	require.NoError(t, db.GetDB().Model(&models.AgentThunderClient{}).
		Where("org_id = ? AND agent_id IN (?)", ou,
			db.GetDB().Model(&models.Agent{}).Select("id").Where("org_id = ? AND name = ?", ou, "attempted")).
		Updates(map[string]any{"attempt_count": 1, "last_error": "response lost"}).Error)
	require.ErrorIs(t, setIdentity("attempted"), utils.ErrAgentHasAMPCredentials, "a pending binding an attempt reached")
	assert.Equal(t, 1, rows("attempted"))

	// A manual retry clears the attempt count, but keeps a scheduled retry.
	// That row may still correspond to an identity already created in Thunder.
	bind("retried")
	require.NoError(t, db.GetDB().Model(&models.AgentThunderClient{}).
		Where("org_id = ? AND agent_id IN (?)", ou,
			db.GetDB().Model(&models.Agent{}).Select("id").Where("org_id = ? AND name = ?", ou, "retried")).
		Updates(map[string]any{"attempt_count": 0, "last_error": "", "next_retry_at": time.Now()}).Error)
	require.ErrorIs(t, setIdentity("retried"), utils.ErrAgentHasAMPCredentials)
	assert.Equal(t, 1, rows("retried"))

	bind("provisioned")
	require.NoError(t, db.GetDB().Model(&models.AgentThunderClient{}).
		Where("org_id = ? AND agent_id IN (?)", ou,
			db.GetDB().Model(&models.Agent{}).Select("id").Where("org_id = ? AND name = ?", ou, "provisioned")).
		Updates(map[string]any{"status": models.AgentThunderStatusFailed, "thunder_agent_id": "t-1"}).Error)
	require.ErrorIs(t, setIdentity("provisioned"), utils.ErrAgentHasAMPCredentials, "a failed binding with a Thunder identity")
}

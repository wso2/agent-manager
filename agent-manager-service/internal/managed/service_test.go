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
package managed

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/coreext"
	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/db/dbtest"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/modkit/contracts/managedv1"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/httpx"
	"github.com/wso2/agent-manager/agent-manager-service/repositories"
	"github.com/wso2/agent-manager/agent-manager-service/services"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
	"github.com/wso2/agent-manager/agent-manager-service/vault/vaulttest"
)

// fixture is a Service over the integration database and a fresh organization.
type fixture struct {
	svc   *Service
	ou    string
	org   uuid.UUID
	repos struct {
		templates repositories.LLMProviderTemplateRepository
		providers repositories.LLMProviderRepository
		servers   repositories.MCPServerRepository
		endpoints repositories.ModelEndpointRepository
	}
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	gdb := db.GetDB()
	secrets := repositories.NewSecretStore(vaulttest.Local(t))
	f := &fixture{ou: dbtest.Org(t, gdb)}
	f.org = uuid.MustParse(f.ou)
	f.repos.templates = repositories.NewLLMProviderTemplateRepo(gdb)
	f.repos.providers = repositories.NewLLMProviderRepo(gdb, secrets)
	f.repos.servers = repositories.NewMCPServerRepo(gdb, secrets)
	f.repos.endpoints = repositories.NewModelEndpointRepo(gdb)
	templates := services.NewLLMProviderTemplateService(f.repos.templates)
	f.svc = NewService(gdb, templates, services.NewLLMProviderService(f.repos.providers, templates),
		services.NewMCPServerService(f.repos.servers, nil), f.repos.templates, f.repos.providers, f.repos.servers,
		services.NewModelService(repositories.NewModelRepo(gdb), f.repos.endpoints), f.repos.endpoints,
		repositories.NewModelRepo(gdb))
	return f
}

// apply runs one Apply in its own transaction, committed unless it fails.
func (f *fixture) apply(module, kind string, spec any, revision int64) (modkit.ApplyResult, error) {
	var res modkit.ApplyResult
	err := db.GetDB().Transaction(func(tx *gorm.DB) error {
		var err error
		res, err = f.svc.Apply(context.Background(), tx, f.org, module, kind, spec, revision, "prod-eu")
		return err
	})
	return res, err
}

func (f *fixture) detach(module, kind, handle string) error {
	return db.GetDB().Transaction(func(tx *gorm.DB) error {
		return f.svc.Detach(context.Background(), tx, f.org, module, kind, handle)
	})
}

func key(v string) *string { return &v }

func provider(handle, credential string) managedv1.Provider {
	return managedv1.Provider{
		Handle: handle, DisplayName: handle, Template: "openai",
		Main: &managedv1.Endpoint{URL: "https://api.openai.com/v1", AuthType: "api-key", AuthHeader: "Authorization", Credential: key(credential)},
	}
}

func server(handle string) managedv1.Server {
	return managedv1.Server{Handle: handle, DisplayName: handle, Upstream: managedv1.Endpoint{URL: "https://mcp.example.com/mcp"}}
}

func template(handle string) managedv1.Template {
	return managedv1.Template{Handle: handle, DisplayName: handle, EndpointURL: "https://llm.example.com"}
}

// counting counts the resource events raised.
type counting struct{ events atomic.Int32 }

func (c *counting) Begin(context.Context, string) coreext.Operation { return c }
func (c *counting) Capability(string) (any, bool)                   { return nil, false }

func (c *counting) Run(context.Context, *gorm.DB, modkit.Phase, modkit.HookRequest) error { return nil }

func (c *counting) Emit(context.Context, *gorm.DB, modkit.Event) error { c.events.Add(1); return nil }

func TestKindsMatchTheContract(t *testing.T) {
	assert.ElementsMatch(t, []string{
		string(managedv1.LLMProviderTemplate), string(managedv1.LLMProvider), string(managedv1.MCPServer),
		string(managedv1.ModelEndpoint), string(managedv1.Model),
	}, newFixture(t).svc.Kinds())
	assert.Equal(t, models.ManagedKindModel, string(managedv1.Model))
	assert.Equal(t, models.ManagedKindModelEndpoint, string(managedv1.ModelEndpoint))
	assert.Equal(t, models.ManagedKindLLMProviderTemplate, string(managedv1.LLMProviderTemplate))
	assert.Equal(t, models.ManagedKindLLMProvider, string(managedv1.LLMProvider))
	assert.Equal(t, models.ManagedKindMCPServer, string(managedv1.MCPServer))
}

func TestApplyCreatesAndRecordsTheOwner(t *testing.T) {
	f := newFixture(t)
	for kind, spec := range map[string]any{
		models.ManagedKindLLMProviderTemplate: template("made"),
		models.ManagedKindLLMProvider:         provider("made", "sk"),
		models.ManagedKindMCPServer:           server("made"),
	} {
		res, err := f.apply("ai-gateway", kind, spec, 100)
		require.NoError(t, err, kind)
		assert.Equal(t, modkit.OutcomeCreated, res.Outcome, kind)
		rec, err := f.svc.Lookup(context.Background(), db.GetDB(), kind, uuid.MustParse(res.ID))
		require.NoError(t, err)
		require.NotNil(t, rec, kind)
		assert.Equal(t, "ai-gateway", rec.Manager)
		assert.EqualValues(t, 100, rec.Revision)
		assert.Equal(t, "prod-eu", rec.SourceLabel)
	}
	got, err := f.repos.providers.Get(context.Background(), f.ou, "made")
	require.NoError(t, err)
	assert.Equal(t, "module:ai-gateway", got.CreatedBy)
}

func TestApplyNewerUpdatesOlderIsStale(t *testing.T) {
	f := newFixture(t)
	events := &counting{}
	coreext.Set(events)
	t.Cleanup(func() { coreext.Set(coreext.Static(nil)) })

	_, err := f.apply("ai-gateway", models.ManagedKindMCPServer, server("s"), 10)
	require.NoError(t, err)
	newer := server("s")
	newer.DisplayName = "Newer"
	res, err := f.apply("ai-gateway", models.ManagedKindMCPServer, newer, 20)
	require.NoError(t, err)
	assert.Equal(t, modkit.OutcomeUpdated, res.Outcome)
	before := events.events.Load()

	older := server("s")
	older.DisplayName = "Older"
	for _, rev := range []int64{20, 15} {
		res, err = f.apply("ai-gateway", models.ManagedKindMCPServer, older, rev)
		require.NoError(t, err)
		assert.Equal(t, modkit.OutcomeStale, res.Outcome)
	}
	assert.Equal(t, before, events.events.Load(), "a stale apply raises no event")
	got, err := f.repos.servers.Get(context.Background(), f.ou, "s")
	require.NoError(t, err)
	assert.Equal(t, "Newer", got.DisplayName)
}

func TestApplyKeepsAServerListTheModuleSendsAsNil(t *testing.T) {
	f := newFixture(t)
	first := server("listed")
	first.Tools, first.Prompts = json.RawMessage(`[{"name":"ask"}]`), json.RawMessage(`[{"name":"plan"}]`)
	_, err := f.apply("ai-gateway", models.ManagedKindMCPServer, first, 10)
	require.NoError(t, err)

	next := server("listed")
	next.Prompts = json.RawMessage(`[]`)
	res, err := f.apply("ai-gateway", models.ManagedKindMCPServer, next, 20)

	require.NoError(t, err)
	assert.Equal(t, modkit.OutcomeUpdated, res.Outcome)
	got, err := f.repos.servers.Get(context.Background(), f.ou, "listed")
	require.NoError(t, err)
	assert.JSONEq(t, `[{"name":"ask"}]`, string(got.Tools), "a nil list keeps the stored one")
	assert.JSONEq(t, `[]`, string(got.Prompts), "an empty list clears it")
}

func TestApplyClashes(t *testing.T) {
	f := newFixture(t)
	_, err := f.repos.providers.Create(context.Background(), f.ou, repositories.LLMProviderInput{
		Handle: "users", DisplayName: "U", Template: "openai",
		Upstream: models.LLMProviderUpstream{Main: &models.LLMProviderEndpoint{URL: "https://api.openai.com/v1"}},
	})
	require.NoError(t, err)
	_, err = f.apply("other", models.ManagedKindLLMProvider, provider("theirs", "sk"), 1)
	require.NoError(t, err)

	for name, c := range map[string]struct {
		kind  string
		spec  any
		owner string
	}{
		"user row":       {models.ManagedKindLLMProvider, provider("users", "sk"), "user"},
		"built-in":       {models.ManagedKindLLMProviderTemplate, template("openai"), "builtin"},
		"another module": {models.ManagedKindLLMProvider, provider("theirs", "sk"), "module:other"},
	} {
		_, err := f.apply("ai-gateway", c.kind, c.spec, 5)
		var clash *modkit.ClashError
		require.ErrorAs(t, err, &clash, name)
		assert.Equal(t, c.owner, clash.Owner, name)
	}
}

func TestApplyKeepsTheUsersDescription(t *testing.T) {
	f := newFixture(t)
	first := server("described")
	first.Description = "from the gateway"
	_, err := f.apply("ai-gateway", models.ManagedKindMCPServer, first, 1)
	require.NoError(t, err)
	_, err = f.repos.servers.Update(context.Background(), f.ou, repositories.MCPServerInput{
		Handle: "described", DisplayName: "described", Description: "edited by a user",
		Upstream: models.MCPServerUpstream{URL: "https://mcp.example.com/mcp"},
	})
	require.NoError(t, err)
	again := server("described")
	again.Description = "from the gateway, again"
	_, err = f.apply("ai-gateway", models.ManagedKindMCPServer, again, 2)
	require.NoError(t, err)
	got, err := f.repos.servers.Get(context.Background(), f.ou, "described")
	require.NoError(t, err)
	assert.Equal(t, "edited by a user", got.Description)
}

// A module's model providers are stored as the API would store them, so the document a user gets back and saves
// compares equal to what is stored.
func TestApplyStoresModelProvidersInTheAPIShape(t *testing.T) {
	f := newFixture(t)
	p := provider("shaped", "sk")
	p.ModelProviders = json.RawMessage(`[{"id":"openai","name":"OpenAI","notInTheAPI":true,"models":[]}]`)
	_, err := f.apply("ai-gateway", models.ManagedKindLLMProvider, p, 1)
	require.NoError(t, err)
	var row models.LLMProvider
	require.NoError(t, db.GetDB().Where("org_id = ? AND handle = ?", f.org, "shaped").Take(&row).Error)
	assert.JSONEq(t, `[{"id":"openai","name":"OpenAI","models":[]}]`, string(row.ModelProviders))

	bad := provider("bad-shape", "sk")
	bad.ModelProviders = json.RawMessage(`{"not":"a list"}`)
	_, err = f.apply("ai-gateway", models.ManagedKindLLMProvider, bad, 1)
	assert.NotNil(t, httpx.IsValidationError(err), "a malformed list is refused as REST refuses it, got %v", err)
}

func TestApplyRejectsWhatRESTRejects(t *testing.T) {
	f := newFixture(t)
	unknownTemplate := provider("p1", "sk")
	unknownTemplate.Template = "missing"
	userInfo := server("m1")
	userInfo.Upstream.URL = "https://user:pw@mcp.example.com/mcp"
	emptyKey := provider("p2", "")
	for name, c := range map[string]struct {
		kind string
		spec any
	}{
		"unknown template": {models.ManagedKindLLMProvider, unknownTemplate},
		"user info in url": {models.ManagedKindMCPServer, userInfo},
		"bad handle":       {models.ManagedKindMCPServer, server("a b")},
		"empty credential": {models.ManagedKindLLMProvider, emptyKey},
	} {
		_, err := f.apply("ai-gateway", c.kind, c.spec, 1)
		require.Error(t, err, name)
		assert.NotNil(t, httpx.IsValidationError(err), "%s: a validation error, got %v", name, err)
	}
}

func TestConcurrentFirstAppliesCreateOnce(t *testing.T) {
	f := newFixture(t)
	var wg sync.WaitGroup
	results := make([]modkit.ApplyResult, 2)
	errs := make([]error, 2)
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = f.apply("ai-gateway", models.ManagedKindLLMProvider, provider("raced", "sk"), int64(10+i))
		}()
	}
	wg.Wait()
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	var created int
	for _, r := range results {
		if r.Outcome == modkit.OutcomeCreated {
			created++
		}
	}
	assert.Equal(t, 1, created)
	var orphans int64
	require.NoError(t, db.GetDB().Table("secrets").
		Where("org_id = ? AND owner_kind = ? AND owner_id NOT IN (SELECT id FROM llm_providers)", f.org, modkit.ResourceLLMProvider).
		Count(&orphans).Error)
	assert.Zero(t, orphans)
}

func TestDetachMakesAUserRow(t *testing.T) {
	f := newFixture(t)
	res, err := f.apply("ai-gateway", models.ManagedKindLLMProvider, provider("kept", "sk"), 1)
	require.NoError(t, err)
	require.NoError(t, f.detach("ai-gateway", models.ManagedKindLLMProvider, "kept"))
	rec, err := f.svc.Lookup(context.Background(), db.GetDB(), models.ManagedKindLLMProvider, uuid.MustParse(res.ID))
	require.NoError(t, err)
	assert.Nil(t, rec, "no longer managed")
	_, err = f.repos.providers.Get(context.Background(), f.ou, "kept")
	require.NoError(t, err, "the row stays")

	_, err = f.apply("ai-gateway", models.ManagedKindLLMProvider, provider("kept", "sk"), 2)
	var clash *modkit.ClashError
	require.ErrorAs(t, err, &clash, "a detached row is a user's row")
	assert.Equal(t, "user", clash.Owner)
}

func TestDetachOfAnotherModulesRowIsRefused(t *testing.T) {
	f := newFixture(t)
	_, err := f.apply("other", models.ManagedKindMCPServer, server("theirs"), 1)
	require.NoError(t, err)
	err = f.detach("ai-gateway", models.ManagedKindMCPServer, "theirs")
	var clash *modkit.ClashError
	require.ErrorAs(t, err, &clash)
	assert.Equal(t, "module:other", clash.Owner)
	require.ErrorIs(t, f.detach("ai-gateway", models.ManagedKindMCPServer, "nothing"), modkit.ErrNotFound)
}

func TestListNamesTheModulesRows(t *testing.T) {
	f := newFixture(t)
	for _, h := range []string{"a", "b"} {
		_, err := f.apply("ai-gateway", models.ManagedKindMCPServer, server(h), 7)
		require.NoError(t, err)
	}
	_, err := f.apply("other", models.ManagedKindMCPServer, server("c"), 7)
	require.NoError(t, err)
	rows, err := f.svc.List(context.Background(), f.org, "ai-gateway", models.ManagedKindMCPServer)
	require.NoError(t, err)
	var handles []string
	for _, r := range rows {
		handles = append(handles, r.Handle)
		assert.EqualValues(t, 7, r.Revision)
	}
	assert.ElementsMatch(t, []string{"a", "b"}, handles)
}

func TestUnknownKindIsRefused(t *testing.T) {
	_, err := newFixture(t).apply("ai-gateway", "widget/v1", nil, 1)
	require.Error(t, err)
	assert.False(t, errors.Is(err, modkit.ErrManagedClash))
}

// A record whose row is gone (deleted between List's two reads) is left out, not listed with an empty handle.
func TestListLeavesOutRowsThatAreGone(t *testing.T) {
	f := newFixture(t)
	_, err := f.apply("ai-gateway", models.ManagedKindMCPServer, server("here"), 1)
	require.NoError(t, err)
	_, err = insertTx(context.Background(), db.GetDB(), &models.ManagedResource{
		Kind: models.ManagedKindMCPServer, ResourceID: uuid.New(), OrgID: f.org, Manager: "ai-gateway", Revision: 1, UpdatedAt: dbx.Now(),
	})
	require.NoError(t, err)
	rows, err := f.svc.List(context.Background(), f.org, "ai-gateway", models.ManagedKindMCPServer)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "here", rows[0].Handle)
}

// A source label of 255 characters is accepted however many bytes they take.
func TestApplyCountsSourceLabelCharacters(t *testing.T) {
	f := newFixture(t)
	err := db.GetDB().Transaction(func(tx *gorm.DB) error {
		_, err := f.svc.Apply(context.Background(), tx, f.org, "ai-gateway", models.ManagedKindMCPServer,
			server("accented"), 1, strings.Repeat("é", 255))
		return err
	})
	require.NoError(t, err)
}

// A source label is at most 255 characters on every database.
func TestApplyRefusesALongSourceLabel(t *testing.T) {
	f := newFixture(t)
	err := db.GetDB().Transaction(func(tx *gorm.DB) error {
		_, err := f.svc.Apply(context.Background(), tx, f.org, "ai-gateway", models.ManagedKindMCPServer,
			server("labelled"), 1, strings.Repeat("x", 256))
		return err
	})
	require.Error(t, err)
	assert.NotNil(t, httpx.IsValidationError(err))
	_, err = f.repos.servers.Get(context.Background(), f.ou, "labelled")
	require.Error(t, err, "nothing written")
}

func TestAdminDetach(t *testing.T) {
	f := newFixture(t)
	ctx := audit.WithRecorder(context.Background(), audit.NewNoopRecorder())
	_, err := f.apply("ai-gateway", models.ManagedKindMCPServer, server("held"), 1)
	require.NoError(t, err)
	_, err = f.repos.servers.Create(context.Background(), f.ou, repositories.MCPServerInput{
		Handle: "users", DisplayName: "users", Upstream: models.MCPServerUpstream{URL: "https://mcp.example.com/mcp"},
	})
	require.NoError(t, err)

	assert.ErrorIs(t, f.svc.AdminDetach(ctx, f.ou, models.ManagedKindMCPServer, "missing"), utils.ErrMCPServerNotFound)
	assert.ErrorIs(t, f.svc.AdminDetach(ctx, f.ou, models.ManagedKindMCPServer, "users"), utils.ErrNotManaged)
	assert.Error(t, f.svc.AdminDetach(ctx, f.ou, "unknown/v1", "held"))

	err = f.svc.AdminDetach(context.Background(), f.ou, models.ManagedKindMCPServer, "held")
	require.ErrorIs(t, err, audit.ErrRecorderUnavailable, "a detach that cannot be recorded is refused")
	recs, err := f.svc.List(context.Background(), f.org, "ai-gateway", models.ManagedKindMCPServer)
	require.NoError(t, err)
	assert.Len(t, recs, 1, "the refused detach left the server managed")

	require.NoError(t, f.svc.AdminDetach(ctx, f.ou, models.ManagedKindMCPServer, "held"))
	recs, err = f.svc.List(context.Background(), f.org, "ai-gateway", models.ManagedKindMCPServer)
	require.NoError(t, err)
	assert.Empty(t, recs)
}

func TestApplyStoresNoModelProvidersForAnEmptyList(t *testing.T) {
	f := newFixture(t)
	p := provider("empty-models", "sk")
	p.ModelProviders = json.RawMessage(`[]`)
	_, err := f.apply("ai-gateway", models.ManagedKindLLMProvider, p, 1)
	require.NoError(t, err)
	var row models.LLMProvider
	require.NoError(t, db.GetDB().Where("org_id = ? AND handle = ?", f.org, "empty-models").Take(&row).Error)
	assert.Empty(t, row.ModelProviders)

	p.ModelProviders = json.RawMessage(`"not a list"`)
	_, err = f.apply("ai-gateway", models.ManagedKindLLMProvider, p, 2)
	assert.NotNil(t, httpx.IsValidationError(err), "an update with a malformed list is refused, got %v", err)
}

func TestLookupReportsAModuleAsOffBeforeTheHostExists(t *testing.T) {
	f := newFixture(t)
	res, err := f.apply("ai-gateway", models.ManagedKindMCPServer, server("early"), 1)
	require.NoError(t, err)
	got, err := NewLookup(db.GetDB()).Statuses(context.Background(), models.ManagedKindMCPServer, []string{res.ID, "not-a-uuid"})
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "ai-gateway", got[res.ID].ManagerDisplayName)
	assert.False(t, got[res.ID].ManagerActive)
}

func modelEndpoint(handle, context string) managedv1.ModelEndpointSpec {
	return managedv1.ModelEndpointSpec{
		Handle: handle, DisplayName: handle, Version: "v1.0", Context: context, InboundFormat: models.ModelInboundOpenAI,
	}
}

// A gateway pushes the built-in endpoint it provisions: the row then stands for it, read-only to users.
func TestApplyImportsTheBuiltInModelEndpoint(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	res, err := f.apply("ai-gateway", models.ManagedKindModelEndpoint, modelEndpoint("openai", "/openai/v1"), 10)
	require.NoError(t, err)
	assert.Equal(t, modkit.OutcomeCreated, res.Outcome)

	got, err := f.repos.endpoints.Get(ctx, f.ou, "openai")
	require.NoError(t, err)
	assert.Equal(t, res.ID, got.UUID, "the imported row replaces the synthetic built-in")
	assert.True(t, got.BuiltIn)
	all, err := f.repos.endpoints.List(ctx, f.ou)
	require.NoError(t, err)
	require.Len(t, all, 1, "the built-in endpoint is listed once")
	assert.Equal(t, res.ID, all[0].UUID)

	// A second gateway serves it at its own context; the newer push wins the row.
	res, err = f.apply("ai-gateway", models.ManagedKindModelEndpoint, modelEndpoint("openai", "/edge/openai/v1"), 20)
	require.NoError(t, err)
	assert.Equal(t, modkit.OutcomeUpdated, res.Outcome)
	got, err = f.repos.endpoints.Get(ctx, f.ou, "openai")
	require.NoError(t, err)
	assert.Equal(t, "/edge/openai/v1", got.Context)

	_, err = f.repos.endpoints.Update(ctx, f.ou, repositories.ModelEndpointInput{Handle: "openai", DisplayName: "x", Version: "v1.0"})
	assert.ErrorIs(t, err, utils.ErrModelEndpointBuiltIn)
	assert.ErrorIs(t, f.repos.endpoints.Delete(ctx, f.ou, "openai"), utils.ErrModelEndpointBuiltIn)
	actx := audit.WithRecorder(ctx, audit.NewNoopRecorder())
	assert.ErrorIs(t, f.svc.AdminDetach(actx, f.ou, models.ManagedKindModelEndpoint, "openai"), utils.ErrModelEndpointBuiltIn)
}

// A gateway's own endpoint is locked like any managed row: users may change its description only, and delete it
// only once detached.
func TestManagedModelEndpointIsLocked(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	_, err := f.apply("ai-gateway", models.ManagedKindModelEndpoint, modelEndpoint("partners", "/partners/v1"), 1)
	require.NoError(t, err)

	in := repositories.ModelEndpointInput{
		Handle: "partners", DisplayName: "partners", Version: "v1.0", Context: "/moved/v1", InboundFormat: models.ModelInboundOpenAI,
	}
	_, err = f.repos.endpoints.Update(ctx, f.ou, in)
	var locked *utils.ManagedFieldLockedError
	require.ErrorAs(t, err, &locked)
	assert.Equal(t, []string{"context"}, locked.Fields)

	in.Context, in.Description = "/partners/v1", "Our partners' endpoint"
	_, err = f.repos.endpoints.Update(ctx, f.ou, in)
	require.NoError(t, err, "the description stays editable")
	assert.ErrorIs(t, f.repos.endpoints.Delete(ctx, f.ou, "partners"), utils.ErrManagedByModule)

	// A newer push keeps the user's description.
	newer := modelEndpoint("partners", "/partners/v2")
	_, err = f.apply("ai-gateway", models.ManagedKindModelEndpoint, newer, 2)
	require.NoError(t, err)
	got, err := f.repos.endpoints.Get(ctx, f.ou, "partners")
	require.NoError(t, err)
	assert.Equal(t, "/partners/v2", got.Context)
	assert.Equal(t, "Our partners' endpoint", got.Description)

	require.NoError(t, f.svc.AdminDetach(audit.WithRecorder(ctx, audit.NewNoopRecorder()), f.ou, models.ManagedKindModelEndpoint, "partners"))
	require.NoError(t, f.repos.endpoints.Delete(ctx, f.ou, "partners"), "a detached endpoint can be deleted")
}

func managedModel(handle, modelName, provider string) managedv1.ModelSpec {
	return managedv1.ModelSpec{
		Handle: handle, DisplayName: handle, Version: "v1.0", ModelName: modelName,
		Targets: []managedv1.ModelTarget{{Provider: provider, Name: "gpt-4o"}},
	}
}

// A gateway's Model is locked like any managed row, and a modelName another Model serves is a refusal the gateway
// can read.
func TestManagedModelIsLocked(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	_, err := f.apply("ai-gateway", models.ManagedKindLLMProvider, provider("p", "sk"), 1)
	require.NoError(t, err)
	res, err := f.apply("ai-gateway", models.ManagedKindModel, managedModel("gpt", "gpt-4o", "p"), 1)
	require.NoError(t, err)
	assert.Equal(t, modkit.OutcomeCreated, res.Outcome)

	repo := repositories.NewModelRepo(db.GetDB())
	in := repositories.ModelInput{
		Handle: "gpt", DisplayName: "gpt", Version: "v1.0", ModelName: "renamed",
		Targets: []repositories.ModelTargetInput{{Provider: "p", Name: "gpt-4o"}},
	}
	_, err = repo.Update(ctx, f.ou, in)
	var locked *utils.ManagedFieldLockedError
	require.ErrorAs(t, err, &locked)
	assert.Equal(t, []string{"modelName"}, locked.Fields)
	in.ModelName, in.Description = "gpt-4o", "Served by the edge gateway"
	_, err = repo.Update(ctx, f.ou, in)
	require.NoError(t, err, "the description stays editable")
	assert.ErrorIs(t, repo.Delete(ctx, f.ou, "gpt"), utils.ErrManagedByModule)

	// A newer push keeps the user's description.
	res, err = f.apply("ai-gateway", models.ManagedKindModel, managedModel("gpt", "gpt-4o", "p"), 2)
	require.NoError(t, err)
	assert.Equal(t, modkit.OutcomeUpdated, res.Outcome)
	got, err := repo.Get(ctx, f.ou, "gpt")
	require.NoError(t, err)
	assert.Equal(t, "Served by the edge gateway", got.Description)

	_, err = f.apply("ai-gateway", models.ManagedKindModel, managedModel("other", "gpt-4o", "p"), 1)
	ve := httpx.IsValidationError(err)
	require.NotNil(t, ve, "%v", err)
	assert.Contains(t, ve.Error(), `already serves the model name "gpt-4o"`)

	require.NoError(t, f.svc.AdminDetach(audit.WithRecorder(ctx, audit.NewNoopRecorder()), f.ou, models.ManagedKindModel, "gpt"))
	require.NoError(t, repo.Delete(ctx, f.ou, "gpt"), "a detached Model can be deleted")
}

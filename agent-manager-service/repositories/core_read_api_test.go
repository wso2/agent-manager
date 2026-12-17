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
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/db"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/orgctx"
)

func TestCoreReadAPIReads(t *testing.T) {
	ctx := context.Background()
	gdb := db.GetDB()
	api := NewCoreReadAPI(gdb, nil, nil)
	ou := newOrg(t)
	a1 := ensureAgent(t, ou, "zeta", "bravo")
	a2 := ensureAgent(t, ou, "alpha", "alpha-agent")
	envOf(t, ou, "staging")

	org, err := api.GetOrg(ctx, ou)
	require.NoError(t, err)
	assert.Equal(t, ou, org.ID)

	projects, err := api.ListProjects(ctx, ou)
	require.NoError(t, err)
	require.Len(t, projects, 2)
	assert.Equal(t, "alpha", projects[0].Name, "ordered by name")

	p, err := api.GetProject(ctx, ou, projects[1].ID)
	require.NoError(t, err)
	assert.Equal(t, "zeta", p.Name)
	byName, err := api.GetProjectByName(ctx, ou, "zeta")
	require.NoError(t, err)
	assert.Equal(t, p.ID, byName.ID)

	agents, err := api.ListAgents(ctx, ou, "")
	require.NoError(t, err)
	require.Len(t, agents, 2)
	assert.Equal(t, a2.String(), agents[0].ID, "ordered by name")
	assert.Equal(t, "alpha", agents[0].ProjectName, "the project name is joined in")

	inZeta, err := api.ListAgents(ctx, ou, p.ID)
	require.NoError(t, err)
	require.Len(t, inZeta, 1)
	assert.Equal(t, "bravo", inZeta[0].Name)

	got, err := api.GetAgent(ctx, ou, a1.String())
	require.NoError(t, err)
	assert.Equal(t, "zeta", got.ProjectName)
	got, err = api.GetAgentByName(ctx, ou, "zeta", "bravo")
	require.NoError(t, err)
	assert.Equal(t, a1.String(), got.ID)
	_, err = api.GetAgentByName(ctx, ou, "alpha", "bravo")
	require.ErrorIs(t, err, modkit.ErrNotFound, "the agent is not in that project")

	envs, err := api.ListEnvironments(ctx, ou)
	require.NoError(t, err)
	require.Len(t, envs, 2)
	assert.Equal(t, models.DefaultEnvironmentName, envs[0].Name)
	env, err := api.GetEnvironmentByName(ctx, ou, "staging")
	require.NoError(t, err)
	assert.Equal(t, "staging", env.Name)
}

// Every read is scoped: another org's ids, a context bound to another org, a malformed id, or a missing row all read
// as not found (or an empty list), never as an error a module could tell apart.
func TestCoreReadAPIScoping(t *testing.T) {
	ctx := context.Background()
	gdb := db.GetDB()
	api := NewCoreReadAPI(gdb, nil, nil)
	ou, other := newOrg(t), newOrg(t)
	agent := ensureAgent(t, ou, "p", "a")
	var project models.Project
	require.NoError(t, gdb.Where("org_id = ? AND name = ?", ou, "p").First(&project).Error)
	missing := uuid.New().String()

	notFound := map[string]func(context.Context) error{
		"GetOrg":           func(c context.Context) error { _, err := api.GetOrg(c, ou); return err },
		"GetProject":       func(c context.Context) error { _, err := api.GetProject(c, ou, project.ID.String()); return err },
		"GetAgent":         func(c context.Context) error { _, err := api.GetAgent(c, ou, agent.String()); return err },
		"GetProjectByName": func(c context.Context) error { _, err := api.GetProjectByName(c, ou, "p"); return err },
		"GetAgentByName":   func(c context.Context) error { _, err := api.GetAgentByName(c, ou, "p", "a"); return err },
		"GetEnvironmentByName": func(c context.Context) error {
			_, err := api.GetEnvironmentByName(c, ou, models.DefaultEnvironmentName)
			return err
		},
		"EnsureOrg": func(c context.Context) error { _, err := api.EnsureOrg(c, ou); return err },
	}
	foreignCtx := modkit.WithOrgID(ctx, other)
	for name, call := range notFound {
		require.NoError(t, call(modkit.WithOrgID(ctx, ou)), "%s in its own org", name)
		require.ErrorIs(t, call(foreignCtx), modkit.ErrNotFound, "%s from another org's context", name)
	}

	// Ids of another org, malformed ids and missing rows.
	_, err := api.GetProject(ctx, other, project.ID.String())
	require.ErrorIs(t, err, modkit.ErrNotFound)
	_, err = api.GetAgent(ctx, other, agent.String())
	require.ErrorIs(t, err, modkit.ErrNotFound)
	_, err = api.GetAgent(ctx, ou, "not-a-uuid")
	require.ErrorIs(t, err, modkit.ErrNotFound)
	_, err = api.GetOrg(ctx, missing)
	require.ErrorIs(t, err, modkit.ErrNotFound)
	_, err = api.GetOrg(ctx, "bad")
	require.ErrorIs(t, err, modkit.ErrNotFound)
	_, err = api.GetProject(ctx, ou, missing)
	require.ErrorIs(t, err, modkit.ErrNotFound)
	_, err = api.GetProjectByName(ctx, "bad", "p")
	require.ErrorIs(t, err, modkit.ErrNotFound)
	_, err = api.GetAgentByName(ctx, "bad", "p", "a")
	require.ErrorIs(t, err, modkit.ErrNotFound)
	_, err = api.GetEnvironmentByName(ctx, ou, "nope")
	require.ErrorIs(t, err, modkit.ErrNotFound)
	_, err = api.GetEnvironmentByName(ctx, "bad", "x")
	require.ErrorIs(t, err, modkit.ErrNotFound)
	_, err = api.EnsureOrg(ctx, "bad")
	require.ErrorIs(t, err, modkit.ErrNotFound)

	empty := map[string]func(context.Context, string) (int, error){
		"ListProjects": func(c context.Context, o string) (int, error) { r, err := api.ListProjects(c, o); return len(r), err },
		"ListAgents":   func(c context.Context, o string) (int, error) { r, err := api.ListAgents(c, o, ""); return len(r), err },
		"ListEnvironments": func(c context.Context, o string) (int, error) {
			r, err := api.ListEnvironments(c, o)
			return len(r), err
		},
	}
	for name, list := range empty {
		n, err := list(ctx, ou)
		require.NoError(t, err)
		assert.Positive(t, n, name)
		for _, c := range []struct {
			ctx context.Context
			org string
		}{{foreignCtx, ou}, {ctx, "bad"}, {ctx, other}} {
			n, err := list(c.ctx, c.org)
			require.NoError(t, err, name)
			if c.org != other || name != "ListEnvironments" {
				assert.Zero(t, n, "%s(%s)", name, c.org)
			}
		}
	}
	agents, err := api.ListAgents(ctx, ou, "bad")
	require.NoError(t, err)
	assert.Empty(t, agents, "a malformed project id lists nothing")
}

func TestCoreReadAPIEnsureOrg(t *testing.T) {
	ctx := context.Background()
	api := NewCoreReadAPI(db.GetDB(), nil, nil)
	ou := uuid.Must(uuid.NewV7()).String()
	t.Cleanup(func() { deleteOrg(t, ou) })

	org, err := api.EnsureOrg(ctx, ou)
	require.NoError(t, err)
	assert.Equal(t, ou, org.ID)
	envs, err := api.ListEnvironments(ctx, ou)
	require.NoError(t, err)
	assert.Len(t, envs, 1, "the default environment comes with it")
	again, err := api.EnsureOrg(ctx, ou)
	require.NoError(t, err)
	assert.Equal(t, org, again)
	envs, err = api.ListEnvironments(ctx, ou)
	require.NoError(t, err)
	assert.Len(t, envs, 1, "the second call creates nothing")
}

// GetOrg is a read: an organization that never made a core request is not found, and is not created by asking.
func TestCoreReadAPIGetOrgDoesNotCreate(t *testing.T) {
	gdb := db.GetDB()
	api := NewCoreReadAPI(gdb, nil, nil)
	ou := uuid.Must(uuid.NewV7()).String()
	t.Cleanup(func() { deleteOrg(t, ou) })

	_, err := api.GetOrg(context.Background(), ou)
	require.ErrorIs(t, err, modkit.ErrNotFound)
	var envs int64
	require.NoError(t, gdb.Model(&models.Environment{}).Where("org_id = ?", ou).Count(&envs).Error)
	assert.Zero(t, envs)
}

// The handle is the request's; outside a request, the configured default organization's, else the id.
func TestCoreReadAPIGetOrgHandle(t *testing.T) {
	gdb := db.GetDB()
	api := NewCoreReadAPI(gdb, nil, nil)
	ou := newOrg(t)

	inRequest := orgctx.WithResolvedOrg(context.Background(), orgctx.ResolvedOrg{OUID: ou, OuHandle: "acme"})
	org, err := api.GetOrg(inRequest, ou)
	require.NoError(t, err)
	assert.Equal(t, modkit.Org{ID: ou, Handle: "acme"}, org)

	upper := orgctx.WithResolvedOrg(context.Background(), orgctx.ResolvedOrg{OUID: strings.ToUpper(ou), OuHandle: "acme"})
	org, err = api.GetOrg(upper, ou)
	require.NoError(t, err)
	assert.Equal(t, "acme", org.Handle, "the same UUID in another case is the same organization")

	org, err = api.GetOrg(context.Background(), ou)
	require.NoError(t, err)
	assert.Equal(t, ou, org.Handle, "no request and not the default organization: the id")

	def := config.GetConfig().DefaultOrg
	if def.OUID != "" {
		_, err := EnsureOrg(context.Background(), gdb, def.OUID)
		require.NoError(t, err)
		org, err = api.GetOrg(context.Background(), def.OUID)
		require.NoError(t, err)
		assert.Equal(t, def.Handle, org.Handle)
	}
}

func TestCoreReadAPILockAgent(t *testing.T) {
	ctx := context.Background()
	gdb := db.GetDB()
	api := NewCoreReadAPI(gdb, nil, nil)
	ou, other := newOrg(t), newOrg(t)
	agent := ensureAgent(t, ou, "locks", "locked")

	_, err := api.LockAgent(ctx, nil, ou, agent.String())
	require.ErrorContains(t, err, "needs a transaction")

	err = gdb.Transaction(func(tx *gorm.DB) error {
		got, err := api.LockAgent(ctx, tx, ou, agent.String())
		require.NoError(t, err)
		assert.Equal(t, "locks", got.ProjectName)

		_, err = api.LockAgent(ctx, tx, other, agent.String())
		require.ErrorIs(t, err, modkit.ErrNotFound, "another org's agent")
		_, err = api.LockAgent(ctx, tx, ou, uuid.New().String())
		require.ErrorIs(t, err, modkit.ErrNotFound)
		_, err = api.LockAgent(ctx, tx, ou, "bad")
		require.ErrorIs(t, err, modkit.ErrNotFound)
		_, err = api.LockAgent(modkit.WithOrgID(ctx, other), tx, ou, agent.String())
		require.ErrorIs(t, err, modkit.ErrNotFound)
		return errors.New("rollback")
	})
	require.EqualError(t, err, "rollback")
}

// Modules read the built-in templates and the organization's own, and never
// another organization's.
func TestCoreReadAPILLMProviderTemplates(t *testing.T) {
	ctx := context.Background()
	api := NewCoreReadAPI(db.GetDB(), nil, nil)
	templates := NewLLMProviderTemplateRepo(db.GetDB())
	ou, other := newOrg(t), newOrg(t)
	_, err := templates.Create(ctx, ou, LLMProviderTemplateInput{
		Handle: "inhouse", DisplayName: "In-house", Description: "ours",
		Metadata: &models.LLMProviderTemplateMetadata{
			EndpointURL: "https://llm.internal/v1",
			Auth:        &models.LLMProviderTemplateAuth{Type: "api-key", Header: "x-key", ValuePrefix: "Key "},
		},
	})
	require.NoError(t, err)

	all, err := api.ListLLMProviderTemplates(ctx, ou)
	require.NoError(t, err)
	builtIn := len(models.BuiltInLLMProviderTemplates())
	require.Len(t, all, builtIn+1)
	assert.Equal(t, "openai", all[0].Handle)
	assert.True(t, all[0].BuiltIn)
	assert.Equal(t, modkit.LLMProviderTemplate{
		Handle: "inhouse", DisplayName: "In-house", Description: "ours",
		EndpointURL: "https://llm.internal/v1", AuthType: "api-key", AuthHeader: "x-key", AuthValuePrefix: "Key ",
	}, all[builtIn])

	got, err := api.GetLLMProviderTemplate(ctx, ou, "inhouse")
	require.NoError(t, err)
	assert.Equal(t, all[builtIn], got)
	openai, err := api.GetLLMProviderTemplate(ctx, other, "openai")
	require.NoError(t, err)
	assert.Equal(t, "Bearer ", openai.AuthValuePrefix)

	_, err = api.GetLLMProviderTemplate(ctx, other, "inhouse")
	assert.ErrorIs(t, err, modkit.ErrNotFound, "another organization's template")
	_, err = api.GetLLMProviderTemplate(ctx, ou, "")
	assert.ErrorIs(t, err, modkit.ErrNotFound)
	theirs, err := api.ListLLMProviderTemplates(ctx, other)
	require.NoError(t, err)
	assert.Len(t, theirs, builtIn)
	_, err = api.GetLLMProviderTemplate(modkit.WithOrgID(ctx, other), ou, "inhouse")
	assert.ErrorIs(t, err, modkit.ErrNotFound, "a request of another organization")
}

// Modules read an organization's providers with their credentials by reference only, and read a credential through
// the core, which records the read; another organization's provider or credential is not found.
func TestCoreReadAPILLMProviders(t *testing.T) {
	ctx := context.Background()
	secrets := testSecrets(t)
	records := &recordedAudit{}
	api := NewCoreReadAPI(db.GetDB(), secrets, records)
	providers := NewLLMProviderRepo(db.GetDB(), secrets)
	ou, other := newOrg(t), newOrg(t)
	key := "sk-main"
	created, err := providers.Create(ctx, ou, LLMProviderInput{
		Handle: "openai-main", DisplayName: "OpenAI", Template: "openai",
		Upstream: models.LLMProviderUpstream{
			Main:    &models.LLMProviderEndpoint{URL: "https://api.openai.com/v1", Auth: &models.LLMProviderEndpointAuth{Type: "api-key", Header: "Authorization", Value: &key}},
			Sandbox: &models.LLMProviderEndpoint{URL: "https://sandbox.example.com"},
		},
		ModelProviders: []byte(`[{"id":"openai"}]`),
	})
	require.NoError(t, err)

	got, err := api.GetLLMProvider(ctx, ou, "openai-main")
	require.NoError(t, err)
	assert.Equal(t, created.UUID, got.ID)
	assert.Equal(t, "openai", got.Template)
	assert.JSONEq(t, `[{"id":"openai"}]`, string(got.ModelProviders))
	require.NotNil(t, got.Main)
	assert.Equal(t, modkit.CredentialRef{OrgID: ou, Kind: modkit.ResourceLLMProvider, ID: created.UUID, Endpoint: "main"}, got.Main.Credential)
	require.NotNil(t, got.Sandbox)
	assert.True(t, got.Sandbox.Credential.IsZero(), "an endpoint without auth has no credential")

	byID, err := api.GetLLMProviderByID(ctx, ou, created.UUID)
	require.NoError(t, err)
	assert.Equal(t, got, byID)
	all, err := api.ListLLMProviders(ctx, ou)
	require.NoError(t, err)
	assert.Equal(t, []modkit.LLMProvider{got}, all)

	value, err := api.ReadCredential(ctx, got.Main.Credential)
	require.NoError(t, err)
	assert.Equal(t, key, value)
	require.Len(t, records.events, 1, "the read is recorded")
	assert.Equal(t, "llm_provider:credential_read", string(records.events[0].Action))

	_, err = api.ReadCredential(ctx, got.Sandbox.Credential)
	assert.ErrorIs(t, err, modkit.ErrNotFound)
	foreignRef := got.Main.Credential
	foreignRef.OrgID = other
	_, err = api.ReadCredential(ctx, foreignRef)
	assert.ErrorIs(t, err, modkit.ErrNotFound, "the credential under another organization")
	_, err = api.ReadCredential(modkit.WithOrgID(ctx, other), got.Main.Credential)
	assert.ErrorIs(t, err, modkit.ErrNotFound, "a request of another organization")
	_, err = api.GetLLMProvider(ctx, other, "openai-main")
	assert.ErrorIs(t, err, modkit.ErrNotFound, "another organization's provider")
	_, err = api.GetLLMProviderByID(ctx, ou, "not-a-uuid")
	assert.ErrorIs(t, err, modkit.ErrNotFound)
}

// Modules read an organization's MCP servers with the credential by reference only, and read it through the
// core, which records the read; another organization's server or credential is not found.
func TestCoreReadAPIMCPServers(t *testing.T) {
	ctx := context.Background()
	secrets := testSecrets(t)
	records := &recordedAudit{}
	api := NewCoreReadAPI(db.GetDB(), secrets, records)
	servers := NewMCPServerRepo(db.GetDB(), secrets)
	ou, other := newOrg(t), newOrg(t)
	key := "Bearer mcp-key"
	created, err := servers.Create(ctx, ou, MCPServerInput{
		Handle: "weather", DisplayName: "Weather", Description: "Forecasts",
		Upstream:     models.MCPServerUpstream{URL: "https://mcp.example.com/mcp", Auth: &models.MCPServerAuth{Type: "api-key", Header: "Authorization", Value: &key}},
		SpecVersions: []string{"2025-06-18"},
		Tools:        []byte(`[{"name":"forecast"}]`),
	})
	require.NoError(t, err)
	_, err = servers.Create(ctx, ou, MCPServerInput{
		Handle: "open", DisplayName: "Open", Upstream: models.MCPServerUpstream{URL: "https://open.example.com/mcp"},
	})
	require.NoError(t, err)

	got, err := api.GetMCPServer(ctx, ou, "weather")
	require.NoError(t, err)
	assert.Equal(t, created.UUID, got.ID)
	assert.Equal(t, "Forecasts", got.Description)
	assert.Equal(t, "https://mcp.example.com/mcp", got.Upstream.URL)
	assert.Equal(t, "api-key", got.Upstream.AuthType)
	assert.Equal(t, "Authorization", got.Upstream.AuthHeader)
	assert.Equal(t, modkit.CredentialRef{OrgID: ou, Kind: modkit.ResourceMCPServer, ID: created.UUID}, got.Upstream.Credential)
	assert.Equal(t, []string{"2025-06-18"}, got.SpecVersions)
	assert.JSONEq(t, `[{"name":"forecast"}]`, string(got.Tools))

	byID, err := api.GetMCPServerByID(ctx, ou, created.UUID)
	require.NoError(t, err)
	assert.Equal(t, got, byID)
	all, err := api.ListMCPServers(ctx, ou)
	require.NoError(t, err)
	require.Len(t, all, 2)
	assert.Equal(t, got, all[0])
	assert.True(t, all[1].Upstream.Credential.IsZero(), "a server without auth has no credential")

	value, err := api.ReadCredential(ctx, got.Upstream.Credential)
	require.NoError(t, err)
	assert.Equal(t, key, value)
	require.Len(t, records.events, 1, "the read is recorded")
	assert.Equal(t, "mcp_server:credential_read", string(records.events[0].Action))
	assert.Equal(t, "weather", records.events[0].ResourceName)

	_, err = api.ReadCredential(ctx, all[1].Upstream.Credential)
	assert.ErrorIs(t, err, modkit.ErrNotFound)
	noCredential := got.Upstream.Credential
	noCredential.ID = all[1].ID
	_, err = api.ReadCredential(ctx, noCredential)
	assert.ErrorIs(t, err, modkit.ErrNotFound, "a server without a credential")
	foreignRef := got.Upstream.Credential
	foreignRef.OrgID = other
	_, err = api.ReadCredential(ctx, foreignRef)
	assert.ErrorIs(t, err, modkit.ErrNotFound, "the credential under another organization")
	_, err = api.ReadCredential(modkit.WithOrgID(ctx, other), got.Upstream.Credential)
	assert.ErrorIs(t, err, modkit.ErrNotFound, "a request of another organization")
	_, err = api.GetMCPServer(ctx, other, "weather")
	assert.ErrorIs(t, err, modkit.ErrNotFound, "another organization's server")
	_, err = api.GetMCPServerByID(ctx, ou, "not-a-uuid")
	assert.ErrorIs(t, err, modkit.ErrNotFound)
	theirs, err := api.ListMCPServers(ctx, other)
	require.NoError(t, err)
	assert.Empty(t, theirs)
}

// recordedAudit keeps the audit records written through it.
type recordedAudit struct{ events []audit.Event }

func (r *recordedAudit) Record(_ context.Context, e audit.Event) { r.events = append(r.events, e) }

func (r *recordedAudit) RecordSync(_ context.Context, e audit.Event) error {
	r.events = append(r.events, e)
	return nil
}

func (r *recordedAudit) Close(context.Context) error { return nil }

func TestCoreDefaultOrgID(t *testing.T) {
	// Registered before the variable below, so it runs after it is restored.
	t.Cleanup(func() { require.NoError(t, config.LoadUnchecked("")) })
	t.Setenv("DEFAULT_ORG_OU_ID", "01900000-0000-7000-8000-0000000000aa")
	require.NoError(t, config.LoadUnchecked(""))

	api := NewCoreReadAPI(db.GetDB(), nil, nil)
	assert.Equal(t, "01900000-0000-7000-8000-0000000000aa", api.DefaultOrgID(context.Background()))
}

// ListModelsTargeting lists the Models with a target on the provider, by its id, and only the organization's.
func TestCoreReadAPIListModelsTargeting(t *testing.T) {
	ctx := context.Background()
	secrets := testSecrets(t)
	api := NewCoreReadAPI(db.GetDB(), secrets, nil)
	providers := NewLLMProviderRepo(db.GetDB(), secrets)
	modelRepo := NewModelRepo(db.GetDB())
	ou := newOrg(t)
	provider := func(handle string) string {
		p, err := providers.Create(ctx, ou, LLMProviderInput{
			Handle: handle, DisplayName: handle, Template: "openai",
			Upstream: models.LLMProviderUpstream{Main: &models.LLMProviderEndpoint{URL: "https://api.openai.com/v1"}},
		})
		require.NoError(t, err)
		return p.UUID
	}
	used, unused := provider("used"), provider("unused")
	for _, m := range []struct{ handle, name, target string }{{"a", "gpt-a", "used"}, {"b", "gpt-b", "used"}, {"c", "gpt-c", "unused"}} {
		_, err := modelRepo.Create(ctx, ou, ModelInput{
			Handle: m.handle, DisplayName: m.handle, Version: "v1.0", ModelName: m.name,
			Targets: []ModelTargetInput{{Provider: m.target, Name: "gpt-4o"}},
		})
		require.NoError(t, err)
	}

	got, err := api.ListModelsTargeting(ctx, ou, used)
	require.NoError(t, err)
	var handles []string
	for _, m := range got {
		handles = append(handles, m.Handle)
	}
	assert.Equal(t, []string{"a", "b"}, handles)

	got, err = api.ListModelsTargeting(ctx, newOrg(t), used)
	require.NoError(t, err)
	assert.Empty(t, got, "another organization's Models are not listed")
	_, err = api.ListModelsTargeting(ctx, ou, "not-an-id")
	assert.ErrorIs(t, err, modkit.ErrNotFound)
	got, err = api.ListModelsTargeting(ctx, ou, unused)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "c", got[0].Handle)
}

// The built-in endpoint stands in until a gateway pushes it; once stored, the pushed row is the one modules find, by
// handle and first in the list, with its id, even when it was stored after the organization's own endpoints.
func TestCoreReadAPIBuiltInEndpointOnceStored(t *testing.T) {
	ctx := context.Background()
	api := NewCoreReadAPI(db.GetDB(), testSecrets(t), nil)
	ou := newOrg(t)
	_, err := NewModelEndpointRepo(db.GetDB()).Create(ctx, ou, endpointInput("partners"))
	require.NoError(t, err)

	before, err := api.GetModelEndpoint(ctx, ou, models.BuiltInModelEndpointHandle)
	require.NoError(t, err)
	assert.Empty(t, before.ID, "the stand-in has no id until a gateway pushes the endpoint")

	stored := models.ModelEndpoint{
		ID: uuid.New(), OrgID: uuid.MustParse(ou), Handle: models.BuiltInModelEndpointHandle, DisplayName: "OpenAI",
		Version: "v1.0", Context: "/openai/v1", InboundFormat: "openai", CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	require.NoError(t, db.GetDB().Create(&stored).Error)

	after, err := api.GetModelEndpoint(ctx, ou, models.BuiltInModelEndpointHandle)
	require.NoError(t, err)
	assert.Equal(t, stored.ID.String(), after.ID, "the pushed endpoint replaces the stand-in")
	all, err := api.ListModelEndpoints(ctx, ou)
	require.NoError(t, err)
	var builtIns int
	for _, e := range all {
		if e.Handle == models.BuiltInModelEndpointHandle {
			builtIns++
		}
	}
	assert.Equal(t, 1, builtIns, "listed once")
	require.Len(t, all, 2)
	assert.Equal(t, stored.ID.String(), all[0].ID, "the stored built-in endpoint comes first")
	assert.Equal(t, "partners", all[1].Handle)
	byID, err := api.GetModelEndpointByID(ctx, ou, stored.ID.String())
	require.NoError(t, err)
	assert.Equal(t, models.BuiltInModelEndpointHandle, byID.Handle)
}

func TestCoreReadAPIListTrustedIssuers(t *testing.T) {
	ctx := context.Background()
	secrets := testSecrets(t)
	api := NewCoreReadAPI(db.GetDB(), secrets, &recordedAudit{})
	idps := NewIdentityProviderRepository(db.GetDB(), secrets)
	ou, other := newOrg(t), newOrg(t)
	trusted := registeringIdentityProvider(ou, "entra")
	trusted.DisplayName = "Entra"
	trusted.Config.Issuer = "https://login.example.com/tenant/v2.0"
	require.NoError(t, idps.Create(ctx, trusted))
	require.NoError(t, idps.Create(ctx, registeringIdentityProvider(ou, "no-issuer")))
	foreign := registeringIdentityProvider(other, "foreign")
	foreign.Config.Issuer = "https://foreign.example.com/"
	require.NoError(t, idps.Create(ctx, foreign))

	got, err := api.ListTrustedIssuers(ctx, ou)
	require.NoError(t, err)
	assert.Equal(t, []modkit.TrustedIssuer{{Name: "entra", DisplayName: "Entra", Issuer: "https://login.example.com/tenant/v2.0"}}, got)

	got, err = api.ListTrustedIssuers(modkit.WithOrgID(ctx, other), ou)
	require.NoError(t, err)
	assert.Empty(t, got, "another org's context lists nothing")
}

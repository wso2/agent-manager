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
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/wso2/agent-manager/agent-manager-service/audit"
	"github.com/wso2/agent-manager/agent-manager-service/config"
	"github.com/wso2/agent-manager/agent-manager-service/models"
	"github.com/wso2/agent-manager/agent-manager-service/modkit"
	"github.com/wso2/agent-manager/agent-manager-service/pkg/dbx"
	"github.com/wso2/agent-manager/agent-manager-service/utils"
)

// coreReadAPI is the read API modules get through Runtime.Core. Every query is
// scoped to the organization the caller names, which must be the one of the
// request, hook or event the call is made for; only EnsureOrg creates one.
type coreReadAPI struct {
	db       *gorm.DB
	secrets  *SecretStore
	recorder audit.Recorder
}

// NewCoreReadAPI returns the core read API for modules. Credentials are read from secrets, and each read is recorded
// through the recorder of the caller's ctx, or else through recorder.
func NewCoreReadAPI(db *gorm.DB, secrets *SecretStore, recorder audit.Recorder) modkit.CoreAPI {
	return &coreReadAPI{db: db, secrets: secrets, recorder: recorder}
}

// parseIDs parses ids that address core rows. A malformed id addresses nothing.
func parseIDs(ids ...string) ([]uuid.UUID, error) {
	out := make([]uuid.UUID, 0, len(ids))
	for _, s := range ids {
		id, err := uuid.Parse(s)
		if err != nil {
			return nil, modkit.ErrNotFound
		}
		out = append(out, id)
	}
	return out, nil
}

// orgRows parses an id that narrows a listing. A malformed id lists nothing.
func orgRows(orgID string) (uuid.UUID, bool) {
	id, err := uuid.Parse(orgID)
	return id, err == nil
}

// foreign reports whether ctx belongs to another organization than orgID.
func foreign(ctx context.Context, orgID string) bool {
	own := modkit.OrgID(ctx)
	return own != "" && own != orgID
}

func notFound(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return modkit.ErrNotFound
	}
	return err
}

// GetOrg is the organization if it exists, that is if it has its default environment. A read: it never creates it.
func (c *coreReadAPI) GetOrg(ctx context.Context, orgID string) (modkit.Org, error) {
	if foreign(ctx, orgID) {
		return modkit.Org{}, modkit.ErrNotFound
	}

	ids, err := parseIDs(orgID)
	if err != nil {
		return modkit.Org{}, err
	}
	exists, err := hasDefaultEnvironment(c.db.WithContext(ctx), ids[0])
	if err != nil {
		return modkit.Org{}, err
	}
	if !exists {
		return modkit.Org{}, modkit.ErrNotFound
	}
	return modkit.Org{ID: ids[0].String(), Handle: orgHandle(ctx, ids[0].String())}, nil
}

func toProject(p *models.Project) modkit.Project {
	return modkit.Project{ID: p.ID.String(), OrgID: p.OrgID.String(), Name: p.Name, DisplayName: p.DisplayName, CreatedAt: p.CreatedAt}
}

func (c *coreReadAPI) ListProjects(ctx context.Context, orgID string) ([]modkit.Project, error) {
	if foreign(ctx, orgID) {
		return []modkit.Project{}, nil
	}

	org, ok := orgRows(orgID)
	if !ok {
		return []modkit.Project{}, nil
	}
	var rows []models.Project
	if err := c.db.WithContext(ctx).Where("org_id = ?", org).Order("name").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]modkit.Project, 0, len(rows))
	for i := range rows {
		out = append(out, toProject(&rows[i]))
	}
	return out, nil
}

func (c *coreReadAPI) GetProject(ctx context.Context, orgID, projectID string) (modkit.Project, error) {
	if foreign(ctx, orgID) {
		return modkit.Project{}, modkit.ErrNotFound
	}

	ids, err := parseIDs(orgID, projectID)
	if err != nil {
		return modkit.Project{}, err
	}
	var p models.Project
	if err := c.db.WithContext(ctx).Where("org_id = ? AND id = ?", ids[0], ids[1]).First(&p).Error; err != nil {
		return modkit.Project{}, notFound(err)
	}
	return toProject(&p), nil
}

type agentWithProject struct {
	models.Agent
	ProjectName    string     `gorm:"column:project_name"`
	IdentityID     *uuid.UUID `gorm:"column:identity_id"`
	IdentitySource string     `gorm:"column:identity_source"`
	IdentityIssuer string     `gorm:"column:identity_issuer"`
	IdentityClaims string     `gorm:"column:identity_claims"`
}

func (c *coreReadAPI) agents(ctx context.Context) *gorm.DB {
	return agentQuery(c.db.WithContext(ctx))
}

func agentQuery(db *gorm.DB) *gorm.DB {
	return db.Table("agents").
		Select("agents.*, projects.name AS project_name, ai.id AS identity_id, ai.source AS identity_source, ai.issuer AS identity_issuer, ai.claims AS identity_claims").
		Joins("JOIN projects ON projects.org_id = agents.org_id AND projects.id = agents.project_id").
		Joins("LEFT JOIN agent_external_identities ai ON ai.org_id = agents.org_id AND ai.agent_id = agents.id")
}

func toAgent(a *agentWithProject) modkit.Agent {
	return modkit.Agent{
		ID: a.ID.String(), OrgID: a.OrgID.String(), ProjectID: a.ProjectID.String(), ProjectName: a.ProjectName,
		Name: a.Name, DisplayName: a.DisplayName, Provisioning: a.ProvisioningType, CreatedAt: a.CreatedAt,
	}
}

// firstAgent is the first of rows, which are not empty, with its identity.
func firstAgent(rows []agentWithProject) (modkit.Agent, error) {
	agents, err := toAgents(rows[:1])
	if err != nil {
		return modkit.Agent{}, err
	}
	return agents[0], nil
}

// toAgents maps rows of one organization to agents, with their identities
// from trusted identity providers read in one query.
func toAgents(rows []agentWithProject) ([]modkit.Agent, error) {
	out := make([]modkit.Agent, 0, len(rows))
	for i := range rows {
		a := toAgent(&rows[i])
		if rows[i].IdentityID != nil {
			identity, err := (&models.AgentIdentityRow{
				Source: models.AgentIdentitySource(rows[i].IdentitySource),
				Issuer: rows[i].IdentityIssuer, Claims: rows[i].IdentityClaims,
			}).Identity()
			if err != nil {
				return nil, err
			}
			a.Identity = toModkitIdentity(&identity)
		}
		out = append(out, a)
	}
	return out, nil
}

func (c *coreReadAPI) ListAgents(ctx context.Context, orgID, projectID string) ([]modkit.Agent, error) {
	if foreign(ctx, orgID) {
		return []modkit.Agent{}, nil
	}

	org, ok := orgRows(orgID)
	if !ok {
		return []modkit.Agent{}, nil
	}
	q := c.agents(ctx).Where("agents.org_id = ?", org)
	if projectID != "" {
		pid, ok := orgRows(projectID)
		if !ok {
			return []modkit.Agent{}, nil
		}
		q = q.Where("agents.project_id = ?", pid)
	}
	var rows []agentWithProject
	if err := q.Order("agents.name").Scan(&rows).Error; err != nil {
		return nil, err
	}
	return toAgents(rows)
}

func (c *coreReadAPI) GetAgent(ctx context.Context, orgID, agentID string) (modkit.Agent, error) {
	if foreign(ctx, orgID) {
		return modkit.Agent{}, modkit.ErrNotFound
	}

	ids, err := parseIDs(orgID, agentID)
	if err != nil {
		return modkit.Agent{}, err
	}
	var rows []agentWithProject
	if err := c.agents(ctx).Where("agents.org_id = ? AND agents.id = ?", ids[0], ids[1]).Scan(&rows).Error; err != nil {
		return modkit.Agent{}, err
	}
	if len(rows) == 0 {
		return modkit.Agent{}, modkit.ErrNotFound
	}
	return firstAgent(rows)
}

func (c *coreReadAPI) ListEnvironments(ctx context.Context, orgID string) ([]modkit.Environment, error) {
	if foreign(ctx, orgID) {
		return []modkit.Environment{}, nil
	}

	org, ok := orgRows(orgID)
	if !ok {
		return []modkit.Environment{}, nil
	}
	var rows []models.Environment
	if err := c.db.WithContext(ctx).Where("org_id = ?", org).Order("name").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]modkit.Environment, 0, len(rows))
	for i := range rows {
		out = append(out, toEnvironment(&rows[i]))
	}
	return out, nil
}

func (c *coreReadAPI) GetProjectByName(ctx context.Context, orgID, name string) (modkit.Project, error) {
	if foreign(ctx, orgID) {
		return modkit.Project{}, modkit.ErrNotFound
	}
	ids, err := parseIDs(orgID)
	if err != nil {
		return modkit.Project{}, err
	}
	var p models.Project
	if err := c.db.WithContext(ctx).Where("org_id = ? AND name = ?", ids[0], name).First(&p).Error; err != nil {
		return modkit.Project{}, notFound(err)
	}
	return toProject(&p), nil
}

func (c *coreReadAPI) GetAgentByName(ctx context.Context, orgID, projectName, name string) (modkit.Agent, error) {
	if foreign(ctx, orgID) {
		return modkit.Agent{}, modkit.ErrNotFound
	}
	ids, err := parseIDs(orgID)
	if err != nil {
		return modkit.Agent{}, err
	}
	var rows []agentWithProject
	if err := c.agents(ctx).Where("agents.org_id = ? AND projects.name = ? AND agents.name = ?", ids[0], projectName, name).
		Scan(&rows).Error; err != nil {
		return modkit.Agent{}, err
	}
	if len(rows) == 0 {
		return modkit.Agent{}, modkit.ErrNotFound
	}
	return firstAgent(rows)
}

func toEnvironment(e *models.Environment) modkit.Environment {
	return modkit.Environment{
		ID: e.ID.String(), OrgID: e.OrgID.String(), Name: e.Name, DisplayName: e.DisplayName,
		IsProduction: e.IsProduction, CreatedAt: e.CreatedAt,
	}
}

func (c *coreReadAPI) GetEnvironmentByName(ctx context.Context, orgID, name string) (modkit.Environment, error) {
	if foreign(ctx, orgID) {
		return modkit.Environment{}, modkit.ErrNotFound
	}
	ids, err := parseIDs(orgID)
	if err != nil {
		return modkit.Environment{}, err
	}
	var e models.Environment
	if err := c.db.WithContext(ctx).Where("org_id = ? AND name = ?", ids[0], name).First(&e).Error; err != nil {
		return modkit.Environment{}, notFound(err)
	}
	return toEnvironment(&e), nil
}

// LockAgent locks the agent's row through tx, the caller's transaction, so it
// is held until that transaction ends.
func (c *coreReadAPI) LockAgent(ctx context.Context, tx *gorm.DB, orgID, agentID string) (modkit.Agent, error) {
	if tx == nil {
		return modkit.Agent{}, errors.New("modkit: LockAgent needs a transaction")
	}
	if foreign(ctx, orgID) {
		return modkit.Agent{}, modkit.ErrNotFound
	}
	ids, err := parseIDs(orgID, agentID)
	if err != nil {
		return modkit.Agent{}, err
	}
	if err := dbx.LockRow(tx.WithContext(ctx), "agents", "id", "org_id = ? AND id = ?", ids[0], ids[1]); err != nil {
		return modkit.Agent{}, notFound(err)
	}
	var rows []agentWithProject
	if err := agentQuery(tx.WithContext(ctx)).
		Where("agents.id = ?", ids[1]).Scan(&rows).Error; err != nil {
		return modkit.Agent{}, err
	}
	if len(rows) == 0 {
		return modkit.Agent{}, modkit.ErrNotFound
	}
	return firstAgent(rows)
}

// EnsureOrg makes the organization ready, creating its default environment, as the core does on its first request.
func (c *coreReadAPI) EnsureOrg(ctx context.Context, orgID string) (modkit.Org, error) {
	if foreign(ctx, orgID) {
		return modkit.Org{}, modkit.ErrNotFound
	}
	if _, err := parseIDs(orgID); err != nil {
		return modkit.Org{}, err
	}
	id, err := EnsureOrg(ctx, c.db, orgID)
	if err != nil {
		return modkit.Org{}, err
	}
	return modkit.Org{ID: id.String(), Handle: orgHandle(ctx, id.String())}, nil
}

func toLLMProviderTemplate(t *models.LLMProviderTemplateResponse) modkit.LLMProviderTemplate {
	out := modkit.LLMProviderTemplate{
		Handle: t.Handle, DisplayName: t.DisplayName, Description: t.Description, BuiltIn: t.BuiltIn,
	}
	if m := t.Metadata; m != nil {
		out.EndpointURL, out.LogoURL, out.OpenAPISpecURL = m.EndpointURL, m.LogoURL, m.OpenapiSpecURL
		if a := m.Auth; a != nil {
			out.AuthType, out.AuthHeader, out.AuthValuePrefix = a.Type, a.Header, a.ValuePrefix
		}
	}
	return out
}

// orgLLMProviderTemplates are the organization's own templates, oldest first. A read: it never creates the
// organization.
func (c *coreReadAPI) orgLLMProviderTemplates(ctx context.Context, orgID, handle string) ([]modkit.LLMProviderTemplate, error) {
	org, ok := orgRows(orgID)
	if !ok || foreign(ctx, orgID) {
		return nil, nil
	}
	q := c.db.WithContext(ctx).Where("org_id = ?", org)
	if handle != "" {
		q = q.Where("handle = ?", handle)
	}
	var rows []models.LLMProviderTemplate
	if err := q.Order("created_at, id").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]modkit.LLMProviderTemplate, 0, len(rows))
	for i := range rows {
		t, err := templateResponse(&rows[i])
		if err != nil {
			return nil, err
		}
		out = append(out, toLLMProviderTemplate(t))
	}
	return out, nil
}

// GetLLMProviderTemplate is the built-in template with the handle, or else the organization's.
func (c *coreReadAPI) GetLLMProviderTemplate(ctx context.Context, orgID, handle string) (modkit.LLMProviderTemplate, error) {
	if handle == "" {
		return modkit.LLMProviderTemplate{}, modkit.ErrNotFound
	}
	if t, ok := models.BuiltInLLMProviderTemplate(handle); ok {
		return toLLMProviderTemplate(&t), nil
	}
	rows, err := c.orgLLMProviderTemplates(ctx, orgID, handle)
	if err != nil {
		return modkit.LLMProviderTemplate{}, err
	}
	if len(rows) == 0 {
		return modkit.LLMProviderTemplate{}, modkit.ErrNotFound
	}
	return rows[0], nil
}

// ListLLMProviderTemplates lists the built-in templates, then the organization's.
func (c *coreReadAPI) ListLLMProviderTemplates(ctx context.Context, orgID string) ([]modkit.LLMProviderTemplate, error) {
	builtIn := models.BuiltInLLMProviderTemplates()
	out := make([]modkit.LLMProviderTemplate, 0, len(builtIn))
	for i := range builtIn {
		out = append(out, toLLMProviderTemplate(&builtIn[i]))
	}
	own, err := c.orgLLMProviderTemplates(ctx, orgID, "")
	if err != nil {
		return nil, err
	}
	return append(out, own...), nil
}

// llmProviders are the organization's providers, oldest first, narrowed by where. A read: it never creates the
// organization.
func (c *coreReadAPI) llmProviders(ctx context.Context, orgID, where string, args ...any) ([]modkit.LLMProvider, error) {
	org, ok := orgRows(orgID)
	if !ok || foreign(ctx, orgID) {
		return nil, nil
	}
	q := c.db.WithContext(ctx).Where("org_id = ?", org)
	if where != "" {
		q = q.Where(where, args...)
	}
	var rows []models.LLMProvider
	if err := q.Order("created_at, id").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]modkit.LLMProvider, 0, len(rows))
	for i := range rows {
		p, err := llmProviderResponse(&rows[i])
		if err != nil {
			return nil, err
		}
		out = append(out, LLMProviderForModules(p))
	}
	return out, nil
}

func oneLLMProvider(rows []modkit.LLMProvider, err error) (modkit.LLMProvider, error) {
	if err != nil {
		return modkit.LLMProvider{}, err
	}
	if len(rows) == 0 {
		return modkit.LLMProvider{}, modkit.ErrNotFound
	}
	return rows[0], nil
}

// GetLLMProvider is the organization's provider with the handle.
func (c *coreReadAPI) GetLLMProvider(ctx context.Context, orgID, handle string) (modkit.LLMProvider, error) {
	return oneLLMProvider(c.llmProviders(ctx, orgID, "handle = ?", handle))
}

// GetLLMProviderByID is the organization's provider with the id.
func (c *coreReadAPI) GetLLMProviderByID(ctx context.Context, orgID, id string) (modkit.LLMProvider, error) {
	ids, err := parseIDs(id)
	if err != nil {
		return modkit.LLMProvider{}, err
	}
	return oneLLMProvider(c.llmProviders(ctx, orgID, "id = ?", ids[0]))
}

// ListLLMProviders lists the organization's providers, oldest first.
func (c *coreReadAPI) ListLLMProviders(ctx context.Context, orgID string) ([]modkit.LLMProvider, error) {
	return c.llmProviders(ctx, orgID, "")
}

// mcpServers are the organization's MCP servers, oldest first, narrowed by where. A read: it never creates the
// organization.
func (c *coreReadAPI) mcpServers(ctx context.Context, orgID, where string, args ...any) ([]modkit.MCPServer, error) {
	org, ok := orgRows(orgID)
	if !ok || foreign(ctx, orgID) {
		return nil, nil
	}
	q := c.db.WithContext(ctx).Where("org_id = ?", org)
	if where != "" {
		q = q.Where(where, args...)
	}
	var rows []models.MCPServer
	if err := q.Order("created_at, id").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]modkit.MCPServer, 0, len(rows))
	for i := range rows {
		s, err := mcpServerResponse(&rows[i])
		if err != nil {
			return nil, err
		}
		out = append(out, MCPServerForModules(s))
	}
	return out, nil
}

func oneMCPServer(rows []modkit.MCPServer, err error) (modkit.MCPServer, error) {
	if err != nil {
		return modkit.MCPServer{}, err
	}
	if len(rows) == 0 {
		return modkit.MCPServer{}, modkit.ErrNotFound
	}
	return rows[0], nil
}

// GetMCPServer is the organization's MCP server with the handle.
func (c *coreReadAPI) GetMCPServer(ctx context.Context, orgID, handle string) (modkit.MCPServer, error) {
	return oneMCPServer(c.mcpServers(ctx, orgID, "handle = ?", handle))
}

// GetMCPServerByID is the organization's MCP server with the id.
func (c *coreReadAPI) GetMCPServerByID(ctx context.Context, orgID, id string) (modkit.MCPServer, error) {
	ids, err := parseIDs(id)
	if err != nil {
		return modkit.MCPServer{}, err
	}
	return oneMCPServer(c.mcpServers(ctx, orgID, "id = ?", ids[0]))
}

// ListMCPServers lists the organization's MCP servers, oldest first.
func (c *coreReadAPI) ListMCPServers(ctx context.Context, orgID string) ([]modkit.MCPServer, error) {
	return c.mcpServers(ctx, orgID, "")
}

// ReadCredential reads a credential for no module in particular; modules read through ReadCredentialFor.
func (c *coreReadAPI) ReadCredential(ctx context.Context, ref modkit.CredentialRef) (string, error) {
	return c.ReadCredentialFor(ctx, "", ref)
}

// CredentialVersion is the stored version of the credential ref names, from SQL only: the vault is not opened and
// no credential read is recorded, since no value leaves the store. See modkit.CredentialVersioner.
func (c *coreReadAPI) CredentialVersion(ctx context.Context, ref modkit.CredentialRef) (string, error) {
	if _, _, _, ok := credentialAudit(ref); !ok || foreign(ctx, ref.OrgID) {
		return "", modkit.ErrNotFound
	}
	ids, err := parseIDs(ref.OrgID, ref.ID)
	if err != nil {
		return "", err
	}
	var secretID *uuid.UUID
	if ref.Kind == modkit.ResourceMCPServer {
		secretID, err = mcpServerSecretID(ctx, c.db, ids[0], ids[1])
	} else {
		secretID, err = llmProviderSecretID(ctx, c.db, ids[0], ids[1], ref.Endpoint)
	}
	if err != nil {
		return "", err
	}
	if secretID == nil {
		return "", modkit.ErrNotFound
	}
	if c.secrets == nil {
		return "", ErrNoSecretStore
	}
	tag, found, err := c.secrets.VersionTag(ctx, c.db, *secretID)
	if err != nil {
		return "", err
	}
	if !found {
		return "", modkit.ErrNotFound
	}
	return tag, nil
}

// credentialAudit is how a read of the credential ref names is recorded: its action, its resource and the
// details beside the module. A ref of no kind that keeps credentials is not ok.
func credentialAudit(ref modkit.CredentialRef) (audit.Action, string, []audit.Option, bool) {
	switch {
	case ref.Kind == modkit.ResourceLLMProvider:
		return audit.ActionLLMProviderCredentialRead, audit.ResourceLLMProvider,
			[]audit.Option{audit.Detail("upstream", ref.Endpoint)}, true
	case ref.Kind == modkit.ResourceMCPServer && ref.Endpoint == "":
		// An MCP server has one upstream, named by no endpoint.
		return audit.ActionMCPServerCredentialRead, audit.ResourceMCPServer, nil, true
	}
	return "", "", nil, false
}

// readCredential reads the credential ref names, and the handle of its resource when it exists. A resource the
// organization does not have, or one without the credential, is modkit.ErrNotFound.
func (c *coreReadAPI) readCredential(ctx context.Context, ref modkit.CredentialRef, orgID, id uuid.UUID) (string, string, error) {
	if ref.Kind == modkit.ResourceMCPServer {
		s, value, err := mcpServerCredential(ctx, c.db, c.secrets, orgID, id)
		if errors.Is(err, utils.ErrMCPServerNotFound) {
			return "", "", modkit.ErrNotFound
		}
		if s == nil {
			return "", value, err
		}
		return s.Handle, value, err
	}
	p, value, err := llmProviderCredential(ctx, c.db, c.secrets, orgID, id, ref.Endpoint)
	if errors.Is(err, utils.ErrLLMProviderNotFound) {
		return "", "", modkit.ErrNotFound
	}
	if p == nil {
		return "", value, err
	}
	return p.Handle, value, err
}

// ReadCredentialFor reads the credential ref names for module and records the read. The record is written before
// the value is returned, and a value whose read cannot be recorded is not returned.
func (c *coreReadAPI) ReadCredentialFor(ctx context.Context, module string, ref modkit.CredentialRef) (string, error) {
	action, resource, details, ok := credentialAudit(ref)
	if !ok || foreign(ctx, ref.OrgID) {
		return "", modkit.ErrNotFound
	}
	if !audit.HasRecorder(ctx) && c.recorder != nil {
		// A route the core does not audit, or a worker: the read is recorded all the same.
		ctx = audit.WithRecorder(ctx, c.recorder)
	}
	ids, err := parseIDs(ref.OrgID, ref.ID)
	if err != nil {
		return "", err
	}
	name, value, err := c.readCredential(ctx, ref, ids[0], ids[1])
	if errors.Is(err, modkit.ErrNotFound) {
		return "", modkit.ErrNotFound
	}
	if name == "" {
		name = ref.ID
	}
	opts := append([]audit.Option{
		audit.ResourceNamed(resource, ref.ID, name), audit.Org(ref.OrgID), audit.Detail("module", module),
	}, details...)
	// The read accompanies the request that needed the credential; it does not describe it, so it must not stand in
	// for that request's own record (a gateway's secret:read or deployment:sync, say).
	if err != nil {
		audit.RecordAncillary(ctx, action, append(opts, audit.Result(err))...)
		return "", err
	}
	if err := audit.RecordSyncAncillary(ctx, action, opts...); err != nil {
		return "", fmt.Errorf("refusing to read the credential: %w", err)
	}
	return value, nil
}

func (c *coreReadAPI) ListTrustedIssuers(ctx context.Context, orgID string) ([]modkit.TrustedIssuer, error) {
	if foreign(ctx, orgID) {
		return []modkit.TrustedIssuer{}, nil
	}
	idps, err := TrustedIssuers(ctx, NewIdentityProviderRepository(c.db, c.secrets), orgID)
	if err != nil {
		return nil, err
	}
	platform := strings.TrimRight(strings.TrimSpace(config.GetConfig().Thunder.BaseURL), "/")
	out := make([]modkit.TrustedIssuer, 0, len(idps))
	for _, idp := range idps {
		claims, _ := idp.Config.AgentIDClaims()
		out = append(out, modkit.TrustedIssuer{
			Name: idp.Handle, DisplayName: idp.DisplayName, Issuer: idp.Config.Issuer,
			Platform:      platform != "" && strings.TrimRight(idp.Config.Issuer, "/") == platform,
			AgentIDClaims: claims,
		})
	}
	return out, nil
}

// DefaultOrgID is the configured default organization (default.org_ou_id).
func (c *coreReadAPI) DefaultOrgID(context.Context) string { return config.GetConfig().DefaultOrg.OUID }

// Managed is not bound to a module here: the host binds it, so a module never writes as nobody.
func (c *coreReadAPI) Managed() modkit.ManagedResources { return modkit.UnimplementedManaged{} }

// models are the organization's Models, oldest first, narrowed by where. A read: it never creates the
// organization.
func (c *coreReadAPI) models(ctx context.Context, orgID, where string, args ...any) ([]modkit.Model, error) {
	org, ok := orgRows(orgID)
	if !ok || foreign(ctx, orgID) {
		return nil, nil
	}
	// One snapshot, as a GET reads Models: each Model with its own targets and endpoints.
	var rows []*models.ModelResponse
	err := dbx.ReadSnapshot(c.db.WithContext(ctx), func(tx *gorm.DB) error {
		var err error
		rows, err = (&modelRepo{db: c.db}).rows(ctx, tx, org, ModelFilter{}, where, args...)
		return err
	})
	if err != nil {
		return nil, err
	}
	out := make([]modkit.Model, 0, len(rows))
	for _, m := range rows {
		out = append(out, ModelForModules(m))
	}
	return out, nil
}

func oneModel(rows []modkit.Model, err error) (modkit.Model, error) {
	if err != nil {
		return modkit.Model{}, err
	}
	if len(rows) == 0 {
		return modkit.Model{}, modkit.ErrNotFound
	}
	return rows[0], nil
}

// GetModel is the organization's Model with the handle.
func (c *coreReadAPI) GetModel(ctx context.Context, orgID, handle string) (modkit.Model, error) {
	return oneModel(c.models(ctx, orgID, "handle = ?", handle))
}

// GetModelByID is the organization's Model with the id.
func (c *coreReadAPI) GetModelByID(ctx context.Context, orgID, id string) (modkit.Model, error) {
	ids, err := parseIDs(id)
	if err != nil {
		return modkit.Model{}, err
	}
	return oneModel(c.models(ctx, orgID, "id = ?", ids[0]))
}

// ListModels lists the organization's Models, oldest first.
func (c *coreReadAPI) ListModels(ctx context.Context, orgID string) ([]modkit.Model, error) {
	return c.models(ctx, orgID, "")
}

// ListModelsTargeting lists the organization's Models with a target on the provider, oldest first, through the
// model_targets provider index.
func (c *coreReadAPI) ListModelsTargeting(ctx context.Context, orgID, providerID string) ([]modkit.Model, error) {
	ids, err := parseIDs(providerID)
	if err != nil {
		return nil, err
	}
	org, ok := orgRows(orgID)
	if !ok {
		return nil, nil
	}
	return c.models(ctx, orgID, "id IN (?)",
		c.db.Table("model_targets").Select("model_id").Where("org_id = ? AND provider_id = ?", org, ids[0]))
}

// modelEndpoints are the built-in endpoint and the organization's, oldest first, narrowed by where; the built-in
// one is kept when keep says so.
func (c *coreReadAPI) modelEndpoints(ctx context.Context, orgID string, keep func(*modkit.ModelEndpoint) bool, where string, args ...any) ([]modkit.ModelEndpoint, error) {
	org, ok := orgRows(orgID)
	if !ok || foreign(ctx, orgID) {
		return nil, nil
	}
	q := c.db.WithContext(ctx).Where("org_id = ?", org)
	if where != "" {
		q = q.Where(where, args...)
	}
	var rows []models.ModelEndpoint
	if err := q.Order("created_at, id").Find(&rows).Error; err != nil {
		return nil, err
	}
	// The built-in endpoint comes first: its stand-in until a gateway pushes it, then the pushed row, so a lookup by
	// handle finds the stored endpoint and its id. Which of the two is decided from the rows read above.
	out := []modkit.ModelEndpoint{}
	builtIn := models.BuiltInModelEndpoint(orgID)
	if b := ModelEndpointForModules(&builtIn); keep(&b) && !slices.ContainsFunc(rows, func(e models.ModelEndpoint) bool {
		return e.Handle == models.BuiltInModelEndpointHandle
	}) {
		out = append(out, b)
	}
	for i := range rows {
		e := ModelEndpointForModules(modelEndpointResponse(&rows[i]))
		if e.BuiltIn {
			out = append([]modkit.ModelEndpoint{e}, out...)
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

func oneModelEndpoint(rows []modkit.ModelEndpoint, err error) (modkit.ModelEndpoint, error) {
	if err != nil {
		return modkit.ModelEndpoint{}, err
	}
	if len(rows) == 0 {
		return modkit.ModelEndpoint{}, modkit.ErrNotFound
	}
	return rows[0], nil
}

// GetModelEndpoint is the endpoint with the handle, the built-in one included.
func (c *coreReadAPI) GetModelEndpoint(ctx context.Context, orgID, handle string) (modkit.ModelEndpoint, error) {
	return oneModelEndpoint(c.modelEndpoints(ctx, orgID, func(e *modkit.ModelEndpoint) bool { return e.Handle == handle },
		"handle = ?", handle))
}

// GetModelEndpointByID is the organization's endpoint with the id; the built-in one has none.
func (c *coreReadAPI) GetModelEndpointByID(ctx context.Context, orgID, id string) (modkit.ModelEndpoint, error) {
	ids, err := parseIDs(id)
	if err != nil {
		return modkit.ModelEndpoint{}, err
	}
	return oneModelEndpoint(c.modelEndpoints(ctx, orgID, func(*modkit.ModelEndpoint) bool { return false }, "id = ?", ids[0]))
}

// ListModelEndpoints lists the built-in endpoint and then the organization's, oldest first.
func (c *coreReadAPI) ListModelEndpoints(ctx context.Context, orgID string) ([]modkit.ModelEndpoint, error) {
	return c.modelEndpoints(ctx, orgID, func(*modkit.ModelEndpoint) bool { return true }, "")
}
